#!/usr/bin/env bash
# Opt-in Java auto-instrumentation for one existing systemd service.
set -euo pipefail
umask 077
version=1.14.0
expected_sha256=644d78e0b821347687e276fba96bb3deb75c6dc47d18062a44848ef0c400c3ab
unit= service_name= endpoint=http://127.0.0.1:4318 existing_options= restart=false options_provided=false
usage() {
  cat <<'EOF'
Usage: sudo ./install-java-auto.sh --unit orders.service --service-name orders \
  [--endpoint http://127.0.0.1:4318] \
  [--existing-java-options '<existing JAVA_TOOL_OPTIONS>'] [--restart]

Creates a service-specific systemd drop-in. An existing process picks up the
agent when restarted. Use --restart only when that interruption is acceptable.
EOF
}
while (($#)); do
  case "$1" in
    --unit|--service-name|--endpoint|--existing-java-options)
      (($# >= 2)) || { usage >&2; exit 2; }
      case "$1" in
        --unit) unit=$2;; --service-name) service_name=$2;; --endpoint) endpoint=$2;;
        --existing-java-options) existing_options=$2; options_provided=true;;
      esac
      shift 2;;
    --restart) restart=true; shift;;
    --help) usage; exit 0;;
    *) usage >&2; exit 2;;
  esac
done
[[ $EUID == 0 ]] || { echo 'Run as root.' >&2; exit 1; }
[[ $unit =~ ^[a-zA-Z0-9_.@:-]+\.service$ && $unit != *.\.* ]] || { echo 'Supply an existing systemd .service unit.' >&2; exit 2; }
[[ $service_name =~ ^[a-zA-Z0-9_.-]+$ ]] || { echo 'Supply a valid service name.' >&2; exit 2; }
[[ $existing_options != *$'\n'* && $existing_options != *$'\r'* ]] || { echo 'Existing Java options must be a single line.' >&2; exit 2; }
for command in curl sha256sum python3 systemctl flock; do command -v "$command" >/dev/null || { echo "Missing required command: $command" >&2; exit 1; }; done
python3 - "$endpoint" <<'PY'
import sys
from urllib.parse import urlsplit
url = urlsplit(sys.argv[1])
if url.scheme != 'http' or not url.hostname or url.username or url.password or url.query or url.fragment or url.path not in ('', '/'):
    raise SystemExit('Supply the local Agent HTTP receiver endpoint without a path.')
PY
systemctl cat "$unit" >/dev/null || { echo 'The specified systemd unit does not exist.' >&2; exit 1; }
base=/opt/elastic-partner-java
settings_dir=/etc/elastic-partner-otel/java
dropin_dir="/etc/systemd/system/$unit.d"
dropin="$dropin_dir/90-elastic-otel.conf"
envfile="$settings_dir/$unit.env"
optionsfile="$settings_dir/$unit.previous-options"
# Preserve the operator-supplied previous value across repeated installations.
if ! $options_provided && [[ -f $optionsfile ]]; then
  existing_options=$(cat "$optionsfile")
  options_provided=true
fi
# A systemd unit or its environment files can already contain JVM options.
# Refuse to silently overwrite a detected value. Launcher scripts can also set
# options after systemd starts, so customers must review those separately.
if ! $options_provided; then
  if systemctl show "$unit" --property=Environment --value | grep -q 'JAVA_TOOL_OPTIONS='; then
    echo 'The unit sets JAVA_TOOL_OPTIONS. Pass its existing value with --existing-java-options.' >&2
    exit 1
  fi
  while IFS= read -r row; do
    path=${row%% (*}
    path=${path#-}
    [[ -n $path && $path != "$envfile" ]] || continue
    while IFS= read -r file; do
      if [[ -f $file ]] && grep -Eq '^[[:space:]]*(export[[:space:]]+)?JAVA_TOOL_OPTIONS[[:space:]]*=' "$file"; then
        echo 'A unit environment file sets JAVA_TOOL_OPTIONS. Pass its existing value with --existing-java-options.' >&2
        exit 1
      fi
    done < <(compgen -G "$path" || true)
  done < <(systemctl show "$unit" --property=EnvironmentFiles --value)
fi
install -d -m 0755 "$base"
install -d -m 0700 "$settings_dir"
exec 8>"$settings_dir/install.lock"
flock -x 8
work=$(mktemp -d "$settings_dir/.install.XXXXXX")
trap 'rm -rf "$work"' EXIT
jar="$base/elastic-otel-javaagent-$version.jar"
if [[ ! -f $jar ]] || ! printf '%s  %s\n' "$expected_sha256" "$jar" | sha256sum --check --status; then
  curl --fail --silent --show-error --location --retry 3 --connect-timeout 15 --max-time 300 \
    "https://repo.maven.apache.org/maven2/co/elastic/otel/elastic-otel-javaagent/$version/elastic-otel-javaagent-$version.jar" -o "$work/agent.jar"
  printf '%s  %s\n' "$expected_sha256" "$work/agent.jar" | sha256sum --check --status || { echo 'Java agent checksum mismatch.' >&2; exit 1; }
  install -m 0644 "$work/agent.jar" "$jar.tmp"
  mv -f "$jar.tmp" "$jar"
fi
python3 - "$work/service.env" "$jar" "$service_name" "$endpoint" "$existing_options" <<'PY'
import os, sys
path, jar, service, endpoint, previous = sys.argv[1:]
options = (previous.strip() + ' ' if previous.strip() else '') + '-javaagent:' + jar
values = {'JAVA_TOOL_OPTIONS': options, 'OTEL_SERVICE_NAME': service,
          'OTEL_EXPORTER_OTLP_ENDPOINT': endpoint.rstrip('/'),
          'OTEL_EXPORTER_OTLP_PROTOCOL': 'http/protobuf',
          'OTEL_TRACES_EXPORTER': 'otlp', 'OTEL_METRICS_EXPORTER': 'otlp'}
with open(path, 'w') as output:
    for key, value in values.items():
        output.write(key + '="' + value.replace('\\', '\\\\').replace('"', '\\"') + '"\n')
os.chmod(path, 0o600)
PY
marker="$settings_dir/$unit.applied-sha256"
printf '[Unit]\nWants=elastic-partner-otel.service\nAfter=elastic-partner-otel.service\n\n[Service]\nEnvironmentFile=%s\n' "$envfile" > "$work/dropin.conf"
digest=$(sha256sum "$work/service.env" | cut -d' ' -f1)
unchanged=false
if cmp -s "$work/service.env" "$envfile" && cmp -s "$work/dropin.conf" "$dropin" && [[ -f $marker ]] && [[ $(<"$marker") == "$digest" ]]; then
  unchanged=true
fi
if [[ -e $envfile ]]; then cp -a "$envfile" "$work/previous.env"; fi
if [[ -e $dropin ]]; then cp -a "$dropin" "$work/previous.conf"; fi
if [[ -e $optionsfile ]]; then cp -a "$optionsfile" "$work/previous.options"; fi
if [[ -e $marker ]]; then cp -a "$marker" "$work/previous.marker"; fi
restore() {
  trap - ERR
  if [[ -e $work/previous.env ]]; then cp -a "$work/previous.env" "$envfile"; else rm -f "$envfile"; fi
  if [[ -e $work/previous.conf ]]; then cp -a "$work/previous.conf" "$dropin"; else rm -f "$dropin"; fi
  if [[ -e $work/previous.options ]]; then cp -a "$work/previous.options" "$optionsfile"; else rm -f "$optionsfile"; fi
  if [[ -e $work/previous.marker ]]; then cp -a "$work/previous.marker" "$marker"; else rm -f "$marker"; fi
  systemctl daemon-reload || true
  if $restart; then systemctl restart "$unit" || true; fi
  echo 'Java instrumentation setup failed; previous service settings were restored.' >&2
  exit 1
}
trap restore ERR
install -d -m 0755 "$dropin_dir"
install -m 0600 "$work/service.env" "$envfile"
printf '%s' "$existing_options" > "$optionsfile"
chmod 0600 "$optionsfile"
install -m 0644 "$work/dropin.conf" "$dropin"
systemctl daemon-reload
if $restart; then
  if ! $unchanged || ! systemctl is-active --quiet "$unit"; then
    systemctl restart "$unit"
    sleep 3
    systemctl is-active --quiet "$unit"
    printf '%s' "$digest" > "$marker"
    chmod 0600 "$marker"
    printf 'Java auto-instrumentation is enabled and %s was restarted.\n' "$unit"
  else
    printf 'Java auto-instrumentation is already active for %s.\n' "$unit"
  fi
else
  if ! $unchanged; then rm -f "$marker"; fi
  printf 'Java auto-instrumentation is configured for %s. It will load on the next service restart.\n' "$unit"
fi
trap - ERR
