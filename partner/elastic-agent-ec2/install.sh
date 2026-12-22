#!/usr/bin/env bash
# Installs a standalone Elastic Agent in OTel mode on Linux x86_64.
set -euo pipefail
umask 077
version=9.6.0
expected_sha512=c6bf9714efaaffadf42a06a7281e83fa9bbc17096b0906509e834dac906a0d9379e6646f1a4e2ef36c14f53630018f8c372354180aa3b7229126a6589434f806
source_dir=$(cd "$(dirname "$0")" && pwd)
base=/opt/elastic-partner-otel
settings_dir=/etc/elastic-partner-otel
endpoint= secret_arn= region= environment=production listen_address=127.0.0.1 docker=false
java_unit= java_service= java_existing_options= java_options_provided=false restart_java=false
logs=()
usage() {
  cat <<'EOF'
Usage: sudo ./install.sh --endpoint https://<managed-otlp-endpoint>:443 \
  --secret-arn <writer-key-secret-arn> --region <aws-region> [--environment <name>] \
  [--log-glob <absolute-glob>]... [--listen-address <local-ip>] [--docker] \
  [--java-unit <service>] [--java-service-name <name>] [--restart-java] \
  [--java-existing-options <existing JAVA_TOOL_OPTIONS>]

The secret must contain an encoded API key as plain text or as JSON under
ELASTIC_OTLP_API_KEY or api_key. Default file logs are /var/log/syslog and
/var/log/messages. The default OTLP listeners bind to 127.0.0.1:4317 and :4318.
EOF
}
while (($#)); do
  case "$1" in
    --endpoint|--secret-arn|--region|--environment|--listen-address|--log-glob|--java-unit|--java-service-name|--java-existing-options)
      (($# >= 2)) || { usage >&2; exit 2; }
      case "$1" in
        --endpoint) endpoint=$2;; --secret-arn) secret_arn=$2;; --region) region=$2;;
        --environment) environment=$2;; --listen-address) listen_address=$2;;
        --log-glob) logs+=("$2");;
        --java-unit) java_unit=$2;; --java-service-name) java_service=$2;;
        --java-existing-options) java_existing_options=$2; java_options_provided=true;;
      esac
      shift 2;;
    --docker) docker=true; shift;;
    --restart-java) restart_java=true; shift;;
    --help) usage; exit 0;;
    *) usage >&2; exit 2;;
  esac
done
if [[ -n $java_unit || -n $java_service ]] || $restart_java || $java_options_provided; then
  [[ -n $java_unit && -n $java_service ]] || { echo 'Both --java-unit and --java-service-name are required for Java auto-instrumentation.' >&2; exit 2; }
  [[ -f $source_dir/install-java-auto.sh ]] || { echo 'Missing install-java-auto.sh.' >&2; exit 1; }
fi
[[ $EUID == 0 ]] || { echo 'Run as root.' >&2; exit 1; }
[[ $(uname -m) == x86_64 ]] || { echo 'This package supports Linux x86_64.' >&2; exit 1; }
[[ $secret_arn == arn:*:secretsmanager:*:secret:* && $region =~ ^[a-z0-9-]+$ ]] || { echo 'A secret ARN and AWS region are required.' >&2; exit 2; }
[[ $environment =~ ^[a-zA-Z0-9_.-]+$ ]] || { echo 'Invalid environment.' >&2; exit 2; }
python3 - "$endpoint" "$listen_address" <<'PY'
import ipaddress, sys
from urllib.parse import urlsplit
url = urlsplit(sys.argv[1])
if url.scheme != 'https' or not url.hostname or url.username or url.password or url.query or url.fragment or url.path not in ('', '/'):
    raise SystemExit('Supply the HTTPS Managed OTLP Direct endpoint without a path.')
ipaddress.IPv4Address(sys.argv[2])
PY
((${#logs[@]})) || logs=(/var/log/syslog /var/log/messages)
for path in "${logs[@]}"; do [[ $path == /* ]] || { echo 'Log globs must be absolute paths.' >&2; exit 2; }; done
for command in aws curl python3 tar sha512sum systemctl flock; do command -v "$command" >/dev/null || { echo "Missing required command: $command" >&2; exit 1; }; done
for file in collector.yaml render-config.py elastic-partner-otel.service; do [[ -f $source_dir/$file ]] || { echo "Missing package file: $file" >&2; exit 1; }; done
if $docker && [[ ! -S /var/run/docker.sock ]]; then echo 'Docker socket is unavailable.' >&2; exit 1; fi
install -d -m 0700 "$base" "$settings_dir" /run/elastic-partner-otel
exec 9>"$settings_dir/install.lock"
flock -x 9
work=$(mktemp -d "$base/.install.XXXXXX")
trap 'rm -rf "$work"' EXIT
archive="elastic-agent-$version-linux-x86_64.tar.gz"
release="$base/elastic-agent-$version"
if [[ -x $release/otelcol && -f $release/.partner-verified-sha512 ]] && [[ $(cat "$release/.partner-verified-sha512") == "$expected_sha512" ]]; then
  candidate=$release
else
  curl --fail --silent --show-error --location --retry 3 --connect-timeout 15 --max-time 1800 \
    "https://artifacts.elastic.co/downloads/beats/elastic-agent/$archive" -o "$work/$archive"
  printf '%s  %s\n' "$expected_sha512" "$work/$archive" | sha512sum --check --status || { echo 'Agent checksum mismatch.' >&2; exit 1; }
  tar -xzf "$work/$archive" --no-same-owner -C "$work"
  candidate="$work/elastic-agent-$version-linux-x86_64"
  [[ -x $candidate/otelcol ]] || { echo 'Agent Collector executable is missing.' >&2; exit 1; }
  printf '%s\n' "$expected_sha512" > "$candidate/.partner-verified-sha512"
  [[ ! -e $release ]] || { echo 'Existing unverified release directory needs operator review.' >&2; exit 1; }
fi
install -m 0600 "$source_dir/collector.yaml" "$work/collector.yaml"
install -m 0700 "$source_dir/render-config.py" "$work/render-config.py"
python3 - "$work/settings.json" "$endpoint" "$secret_arn" "$region" "$environment" "$listen_address" "$docker" "${logs[@]}" <<'PY'
import json, os, sys
path, endpoint, secret, region, environment, listen, docker, *logs = sys.argv[1:]
with open(path, 'w') as handle:
    json.dump({'endpoint':endpoint.rstrip('/'), 'secret_arn':secret, 'region':region,
               'environment':environment, 'listen_address':listen, 'docker':docker == 'true',
               'log_globs':logs}, handle)
os.chmod(path, 0o600)
PY
python3 "$work/render-config.py" --settings "$work/settings.json" --output "$work/validated.yaml"
(cd "$candidate" && ELASTIC_AGENT_OTEL=true ./otelcol validate --config="$work/validated.yaml") >/dev/null
if [[ $candidate != "$release" ]]; then mv "$candidate" "$release"; fi
# Preserve the running collector during idempotent bootstrap retries.
needs_restart=false
cmp -s "$work/settings.json" "$settings_dir/settings.json" || needs_restart=true
cmp -s "$source_dir/collector.yaml" "$base/collector.yaml" || needs_restart=true
cmp -s "$source_dir/render-config.py" "$base/render-config.py" || needs_restart=true
cmp -s "$source_dir/elastic-partner-otel.service" /etc/systemd/system/elastic-partner-otel.service || needs_restart=true
[[ $(readlink -f "$base/current" 2>/dev/null || true) == "$release" ]] || needs_restart=true
files=("$settings_dir/settings.json" "$base/collector.yaml" "$base/render-config.py" /etc/systemd/system/elastic-partner-otel.service "$base/current")
mkdir "$work/previous"
for index in "${!files[@]}"; do
  if [[ -e ${files[$index]} || -L ${files[$index]} ]]; then cp -a "${files[$index]}" "$work/previous/$index"; fi
done
was_active=false
systemctl is-active --quiet elastic-partner-otel.service && was_active=true
was_enabled=false
systemctl is-enabled --quiet elastic-partner-otel.service && was_enabled=true
rollback() {
  trap - ERR
  for index in "${!files[@]}"; do
    rm -f "${files[$index]}"
    if [[ -e $work/previous/$index || -L $work/previous/$index ]]; then cp -a "$work/previous/$index" "${files[$index]}"; fi
  done
  systemctl daemon-reload || true
  if $was_active; then systemctl restart elastic-partner-otel.service || true; else systemctl stop elastic-partner-otel.service || true; fi
  if ! $was_enabled; then systemctl disable elastic-partner-otel.service >/dev/null 2>&1 || true; fi
  echo 'Installation failed. The previous service configuration was restored.' >&2
  exit 1
}
trap rollback ERR
install -m 0600 "$work/settings.json" "$settings_dir/settings.json"
install -m 0600 "$source_dir/collector.yaml" "$base/collector.yaml"
install -m 0700 "$source_dir/render-config.py" "$base/render-config.py"
ln -sfn "$release" "$base/current.new"
mv -Tf "$base/current.new" "$base/current"
install -m 0644 "$source_dir/elastic-partner-otel.service" /etc/systemd/system/elastic-partner-otel.service
systemctl daemon-reload
systemctl enable elastic-partner-otel.service >/dev/null
if $needs_restart || ! $was_active; then
  systemctl restart elastic-partner-otel.service
  sleep 3
  systemctl is-active --quiet elastic-partner-otel.service
fi
trap - ERR
printf 'Elastic Agent OTel collector is active.\n'
if [[ -n $java_unit ]]; then
  java_listen=$listen_address
  [[ $java_listen != 0.0.0.0 ]] || java_listen=127.0.0.1
  java_args=(--unit "$java_unit" --service-name "$java_service" --endpoint "http://$java_listen:4318")
  if $java_options_provided; then java_args+=(--existing-java-options "$java_existing_options"); fi
  if $restart_java; then java_args+=(--restart); fi
  bash "$source_dir/install-java-auto.sh" "${java_args[@]}"
fi
