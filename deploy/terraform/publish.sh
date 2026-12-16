#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
umask 077
# Validate and snapshot admission rules before contacting the instance.
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/deploy"
: "${APP_HOST:?}" "${COGNITO_HOST:?}" "${COGNITO_LOGOUT_URL_ENCODED:?}" "${ALLOWLIST_SHA256:?}"
: "${OAUTH2_PROXY_OIDC_ISSUER_URL:?}" "${OAUTH2_PROXY_CLIENT_ID:?}" "${OAUTH2_PROXY_CLIENT_SECRET:?}"
cp deploy/terraform/{allowed-emails.txt,access.sh} "$stage/"
[[ $(sha256sum "$stage/allowed-emails.txt" | cut -d' ' -f1) == "$ALLOWLIST_SHA256" ]] ||
  { echo 'Allowlist changed since plan. Re-plan first.' >&2; exit 1; }
bash "$stage/access.sh" render > "$stage/deploy/allowed-emails.txt"
rm "$stage/allowed-emails.txt" "$stage/access.sh"
ssh_dir=deploy/terraform/.ssh
remote=(ssh -i "$ssh_dir/coinleaf" -o IdentitiesOnly=yes -o BatchMode=yes
  -o ConnectTimeout=6 -o StrictHostKeyChecking=accept-new
  -o "UserKnownHostsFile=$ssh_dir/$INSTANCE_ID" "ubuntu@$PUBLIC_IP")

for attempt in {1..60}; do
  if "${remote[@]}" true 2>/dev/null; then break; fi
  if (( attempt == 60 )); then
    echo "SSH failed. Verify ssh_cidr, the private key and the default subnet route." >&2
    exit 1
  fi
  sleep 5
done

# Send only tracked runtime files, including local edits, and selected settings.
git ls-files -z -- client services db observability docker-compose.yml \
  deploy/Caddyfile deploy/docker-compose.ec2.yml |
  tar -cf - --null -T - | tar -xf - -C "$stage"
# Include the Docker receiver configuration even before the first Git commit.
cp observability/docker-metrics.yml "$stage/observability/docker-metrics.yml"
cp deploy/terraform/install.sh "$stage/"
if [[ -f .env ]]; then
  awk '/^(ELASTIC_VERSION|ELASTIC_OTLP_ENDPOINT|ELASTIC_OTLP_API_KEY|ELASTICSEARCH_URL|ELASTICSEARCH_API_KEY|ANALYTICS_SERVERLESS)=/' .env > "$stage/.env"
fi
cat >> "$stage/.env" <<SETTINGS
NEXT_PUBLIC_API_BASE_URL=/api
NEXT_PUBLIC_OTEL_TRACES_ENDPOINT=/v1/traces
NEXT_PUBLIC_COGNITO_ENABLED=true
CLIENT_ORIGIN=https://$APP_HOST
APP_HOST=$APP_HOST
COGNITO_HOST=$COGNITO_HOST
COGNITO_LOGOUT_URL_ENCODED=$COGNITO_LOGOUT_URL_ENCODED
OAUTH2_PROXY_OIDC_ISSUER_URL=$OAUTH2_PROXY_OIDC_ISSUER_URL
OAUTH2_PROXY_CLIENT_ID=$OAUTH2_PROXY_CLIENT_ID
OAUTH2_PROXY_CLIENT_SECRET=$OAUTH2_PROXY_CLIENT_SECRET
SETTINGS
collector="$stage/observability/otel-collector.yml"
sed -i "s|http://localhost:3000|https://$APP_HOST|g; s/value: local$/value: ec2/" "$collector"
if ! grep -Eq '^ELASTIC_OTLP_ENDPOINT=https://.+' "$stage/.env" ||
   ! grep -Eq '^ELASTIC_OTLP_API_KEY=.+$' "$stage/.env"; then
  sed -i '/^  otlphttp\/elastic-apm:/,/^  debug:/{ /^  debug:/!d; }; s/\[otlphttp\/elastic-apm, debug\]/[debug]/g' "$collector"
  echo 'Elastic OTLP credentials absent. Using local Collector output.'
fi

tar -C "$stage" -czf - . | "${remote[@]}" 'set -e
  umask 077
  release=$(mktemp -d)
  trap '\''rm -rf "$release"'\'' EXIT
  tar -xzf - -C "$release"
  cd "$release"
  sudo bash install.sh'
