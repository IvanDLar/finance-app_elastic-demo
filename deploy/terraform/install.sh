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
install -m 600 .env docker-compose.yml /opt/coinleaf/
cd /opt/coinleaf
# PostgreSQL, APM Server and the Collector read bind mounts as non-root users.
chown -R root:root db observability deploy
chmod 644 db/*.sql observability/*.yml deploy/Caddyfile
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
COMPOSE_PARALLEL_LIMIT=2 "${compose[@]}" build
if ! systemctl restart coinleaf; then
  journalctl -u coinleaf -n 35 --no-pager
  exit 1
fi
for attempt in {1..90}; do
  if curl -fsS --max-time 5 http://127.0.0.1/ >/dev/null &&
     curl -fsS --max-time 5 http://127.0.0.1/api/users >/dev/null; then
    echo 'Coinleaf UI and API ready through Caddy.'
    exit 0
  fi
  sleep 3
done
"${compose[@]}" ps -a
exit 1
