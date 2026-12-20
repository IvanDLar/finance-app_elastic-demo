#!/bin/bash
# Run as root. Assets may be staged at /opt/coinleaf/infra-agent by SSM.
set -euo pipefail
umask 077
base=/opt/coinleaf/infra-agent
settings_dir=/etc/coinleaf-edot
unit=coinleaf-edot.service
version=9.6.0
sha512=c6bf9714efaaffadf42a06a7281e83fa9bbc17096b0906509e834dac906a0d9379e6646f1a4e2ef36c14f53630018f8c372354180aa3b7229126a6589434f806
source_dir=$(cd "$(dirname "$0")" && pwd)
secret_arn=
region=
environment=production
docker=false
handoff=false
rollback=false
enforce=false

fail() { echo "Coinleaf EDOT: $*" >&2; exit 1; }
while (($#)); do
  case "$1" in
    --secret-arn) (($# >= 2)) || fail "missing secret ARN"; secret_arn=$2; shift 2 ;;
    --region) (($# >= 2)) || fail "missing region"; region=$2; shift 2 ;;
    --environment) (($# >= 2)) || fail "missing environment"; environment=$2; shift 2 ;;
    --docker) docker=true; shift ;;
    --handoff) handoff=true; shift ;;
    --rollback) rollback=true; shift ;;
    --enforce-handoff) enforce=true; shift ;;
    *) fail "unknown option" ;;
  esac
done
[[ $EUID == 0 ]] || fail "root required"
role=$(python3 -c 'import json; print(json.load(open("/etc/coinleaf/config.json"))["role"])')
case "$role" in
  app|payments) project="coinleaf-$role" ;;
  users|money|payments_db) project=coinleaf-db ;;
  *) fail "unknown Coinleaf role" ;;
esac

legacy_ids() {
  docker ps -aq --filter "label=com.docker.compose.project=$project" \
    --filter "label=com.docker.compose.service=docker-metrics"
}
stop_legacy() {
  local ids
  ids=$(legacy_ids)
  if [[ -n $ids ]]; then
    [[ $(wc -w <<< "$ids") == 1 ]] || fail "multiple legacy senders found"
    docker update --restart=no "$ids" >/dev/null
    docker stop "$ids" >/dev/null
  fi
}
if $enforce; then
  [[ -f $settings_dir/handoff ]] || exit 0
  # Keep legacy collection running if EDOT cannot start.
  if systemctl start "$unit" && (sleep 3; systemctl is-active --quiet "$unit"); then
    stop_legacy
  else
    echo "Coinleaf EDOT unavailable; leaving legacy sender running." >&2
    exit 1
  fi
  exit 0
fi

install -d -m 0700 "$base" "$settings_dir"
exec 9>"$settings_dir/install.lock"
flock -x 9
if $rollback; then
  [[ $role == app || $role == payments ]] || fail "rollback applies to app or payments"
  # Switch EDOT to host-only before restoring the previous sender.
  [[ -f $settings_dir/settings.json ]] || fail "no installed settings"
  python3 - "$settings_dir/settings.json" <<'PY'
import json, os, pathlib, sys
p = pathlib.Path(sys.argv[1])
s = json.loads(p.read_text())
s["docker"] = False
q = p.with_suffix(".tmp")
q.write_text(json.dumps(s))
os.chmod(q, 0o600)
os.replace(q, p)
PY
  systemctl restart "$unit"
  systemctl is-active --quiet "$unit" || fail "host-only restart failed; legacy sender left unchanged"
  rm -f "$settings_dir/handoff" /etc/systemd/system/coinleaf.service.d/edot-handoff.conf
  systemctl daemon-reload
  ids=$(legacy_ids)
  if [[ -n $ids ]]; then
    [[ $(wc -w <<< "$ids") == 1 ]] || fail "multiple legacy senders found"
    docker update --restart=unless-stopped "$ids" >/dev/null
    docker start "$ids" >/dev/null
  else
    fail "legacy container missing; host-only EDOT remains active. Restore docker-metrics from the pinned Compose release."
  fi
  echo "Coinleaf EDOT: legacy Docker sender restored."
  exit 0
fi
[[ $secret_arn == arn:*:secretsmanager:*:secret:* ]] || fail "valid Secrets Manager ARN required"
[[ $region =~ ^[a-z0-9-]+$ && $environment =~ ^[a-zA-Z0-9_-]+$ ]] || fail "invalid region or environment"
if $handoff; then
  $docker || fail "--handoff requires --docker"
  [[ $role == app || $role == payments ]] || fail "--handoff applies to app or payments"
fi
if [[ -f $settings_dir/handoff ]] && ! $handoff; then
  fail "handoff already active; use --rollback to restore legacy sender"
fi
if [[ $role == users || $role == money || $role == payments_db ]]; then
  $docker || fail "database roles require --docker"
fi

for command in aws python3 curl tar flock sha256sum sha512sum systemctl; do
  command -v "$command" >/dev/null || fail "missing dependency: $command"
done
for file in host.yml docker.yml runtime.py coinleaf-edot.service install.sh; do
  [[ -f $source_dir/$file ]] || fail "missing installer asset"
  if [[ $source_dir != "$base" ]]; then
    install -m 0600 "$source_dir/$file" "$base/$file"
  fi
done
chmod 0700 "$base/install.sh" "$base/runtime.py"

if [[ ! -x $base/elastic-agent/otelcol || ! -x $base/elastic-agent/data/elastic-agent-839f37/components/elastic-otel-collector || ! -f $base/elastic-agent/.verified-version ]]; then
  work=$(mktemp -d "$base/.download.XXXXXX")
  trap 'rm -rf "$work"' EXIT
  archive="elastic-agent-$version-linux-x86_64.tar.gz"
  url="https://artifacts.elastic.co/downloads/beats/elastic-agent/$archive"
  curl --fail --silent --show-error --location --retry 5 --retry-delay 3 \
    --connect-timeout 15 --max-time 1800 "$url" -o "$work/$archive"
  printf '%s  %s\n' "$sha512" "$work/$archive" | sha512sum --check --status \
    || fail "Elastic package SHA-512 mismatch"
  [[ $(uname -m) == x86_64 ]] || fail "only x86_64 is supported"
  prefix="elastic-agent-$version-linux-x86_64"
  # The top-level elastic-agent is a symlink. otelcol calls that executable.
  tar -xzf "$work/$archive" --no-same-owner -C "$work" \
    "$prefix/elastic-agent" "$prefix/otelcol" \
    "$prefix/data/elastic-agent-839f37/elastic-agent" \
    "$prefix/data/elastic-agent-839f37/components/elastic-otel-collector"
  [[ -x $work/$prefix/elastic-agent && -x $work/$prefix/otelcol ]] || fail "missing EDOT binaries"
  install -d -m 0700 "$work/$prefix/data"
  printf '%s\n' "$version" > "$work/$prefix/.verified-version"
  mv "$work/$prefix" "$base/elastic-agent"
  rm -rf "$work"
  trap - EXIT
fi

previous=
[[ ! -f $settings_dir/settings.json ]] || previous=$(cat "$settings_dir/settings.json")
next=$(python3 - "$secret_arn" "$region" "$docker" "$environment" <<'PY'
import json, sys
print(json.dumps(dict(secret_arn=sys.argv[1], region=sys.argv[2], docker=sys.argv[3]=="true", environment=sys.argv[4]), sort_keys=True))
PY
)
before=
[[ ! -f /run/coinleaf-edot/config.yml ]] || before=$(sha256sum /run/coinleaf-edot/config.yml | cut -d' ' -f1)
printf '%s\n' "$next" > "$settings_dir/settings.json"
restore_settings() {
  if [[ -n $previous ]]; then printf '%s\n' "$previous" > "$settings_dir/settings.json"; else rm -f "$settings_dir/settings.json"; fi
}
install -d -m 0700 /run/coinleaf-edot
if ! python3 "$base/runtime.py" || ! (cd "$base/elastic-agent" && ./otelcol validate --config=/run/coinleaf-edot/config.yml) >/dev/null 2>&1; then
  restore_settings
  fail "runtime secret retrieval or collector validation failed; previous service retained"
fi
after=$(sha256sum /run/coinleaf-edot/config.yml | cut -d' ' -f1)
unit_changed=false
if ! cmp -s "$base/coinleaf-edot.service" "/etc/systemd/system/$unit"; then
  install -m 0644 "$base/coinleaf-edot.service" "/etc/systemd/system/$unit"
  systemctl daemon-reload
  unit_changed=true
fi
systemctl enable "$unit" >/dev/null
if [[ $previous != "$next" || $before != "$after" ]] || $unit_changed || ! systemctl is-active --quiet "$unit"; then
  if ! systemctl restart "$unit" || ! (sleep 3; systemctl is-active --quiet "$unit"); then
    restore_settings
    if [[ -n $previous ]]; then systemctl restart "$unit" || true; else systemctl disable --now "$unit" || true; fi
    fail "collector failed to start; previous settings restored"
  fi
fi
if $handoff; then
  docker info >/dev/null 2>&1 || fail "Docker unavailable; legacy sender retained"
  # Persistent drop-in covers older releases that start the legacy Compose service at boot.
  install -d -m 0755 /etc/systemd/system/coinleaf.service.d
  cat > /etc/systemd/system/coinleaf.service.d/edot-handoff.conf <<UNIT
[Service]
ExecStartPost=-$base/install.sh --enforce-handoff
UNIT
  chmod 0644 /etc/systemd/system/coinleaf.service.d/edot-handoff.conf
  touch "$settings_dir/handoff"
  systemctl daemon-reload
  stop_legacy
fi
echo "Coinleaf EDOT: collector active."
