#!/usr/bin/env bash
# Runs as root on the Ubuntu EC2 instance.
set -euo pipefail
cloud-init status --wait
if ! docker compose version >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get -o Acquire::Retries=3 update
  apt-get -o Acquire::Retries=3 install -y docker.io docker-compose-v2 curl
fi
systemctl enable --now docker
echo 'vm.max_map_count=262144' > /etc/sysctl.d/90-coinleaf.conf
sysctl -p /etc/sysctl.d/90-coinleaf.conf
install -d -m 700 /opt/coinleaf
# Replace the source tree without removing any named Compose volumes.
for path in client services db observability deploy; do
  rm -rf "/opt/coinleaf/$path"
  cp -a "$path" /opt/coinleaf/
done
# The release carries Cognito settings. Only the host generates the session key.
# Rotate it on every publish so a removed address loses all existing sessions.
test -s deploy/allowed-emails.txt
install -m 600 .env docker-compose.yml /opt/coinleaf/
session_key=$(openssl rand -hex 16)
printf '\nOAUTH2_PROXY_COOKIE_SECRET=%s\n' "$session_key" >> /opt/coinleaf/.env
unset session_key
cd /opt/coinleaf
# PostgreSQL, APM Server and the Collector read bind mounts as non-root users.
chown -R root:root db observability deploy
chmod 755 deploy/auth
chmod 644 db/*.sql observability/*.yml deploy/Caddyfile deploy/allowed-emails.txt deploy/auth/*
cat > /etc/systemd/system/coinleaf.service <<'UNIT'
[Unit]
Description=Coinleaf Docker Compose
Requires=docker.service
After=docker.service network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
WorkingDirectory=/opt/coinleaf
ExecStart=/usr/bin/docker compose -f docker-compose.yml -f deploy/docker-compose.ec2.yml up -d --remove-orphans
ExecStop=/usr/bin/docker compose -f docker-compose.yml -f deploy/docker-compose.ec2.yml stop
TimeoutStartSec=20min
Restart=on-failure
RestartSec=30

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable coinleaf
compose=(docker compose -f docker-compose.yml -f deploy/docker-compose.ec2.yml)
"${compose[@]}" config --quiet
# Older Compose releases can silently ignore !reset. Refuse to expose a backend.
"${compose[@]}" config --format json | python3 -c '
import json, sys
services = json.load(sys.stdin)["services"]
for name, service in services.items():
    if name != "caddy" and service.get("ports"):
        sys.exit(f"{name} has public ports. Upgrade Docker Compose before deploying.")
'
COMPOSE_PARALLEL_LIMIT=2 "${compose[@]}" build
if ! systemctl restart coinleaf; then
  journalctl -u coinleaf -n 35 --no-pager
  exit 1
fi
host=$(sed -n 's/^APP_HOST=//p' .env)
status() {
  curl --silent --max-time 5 --resolve "$host:443:127.0.0.1" \
    -o /dev/null -w '%{http_code}' "https://$host$1"
}
for attempt in {1..90}; do
  if [[ $(status /) == 302 && $(status /sign-in) == 200 &&
        $(status /signed-out) == 200 && $(status /auth-assets/auth.css) == 200 &&
        $(status /auth-assets/coinleaf-logo.png) == 200 && $(status /oauth2/start) == 302 &&
        $(status /api/users) == 401 && $(status /v1/traces) == 401 ]] &&
     "${compose[@]}" exec -T caddy wget -q -O /dev/null http://client-ui:3000/ &&
     "${compose[@]}" exec -T caddy wget -q -O /dev/null http://external-communications:8080/api/users; then
    echo 'HTTPS login gate ready. Anonymous API and trace requests rejected.'
    exit 0
  fi
  sleep 3
done
"${compose[@]}" ps -a
exit 1
