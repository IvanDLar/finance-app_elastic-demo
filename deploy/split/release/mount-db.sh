#!/bin/bash
set -euo pipefail
volume=$(python3 -c 'import json; print(json.load(open("/etc/coinleaf/config.json"))["volume_id"])')
serial=${volume//-/}
device=
for attempt in $(seq 1 300); do
  device=$(lsblk -dn -o SERIAL,PATH | awk -v serial="$serial" '$1 == serial {print $2}')
  [ -n "$device" ] && break
  sleep 2
done
[ -b "$device" ] || { echo "Dedicated EBS volume not found" >&2; exit 1; }
filesystem=$(blkid -s TYPE -o value "$device" || true)
if [ -z "$filesystem" ]; then
  [ "$(lsblk -nr -o PATH "$device" | wc -l)" -eq 1 ] || exit 1
  [ -z "$(wipefs --no-act --noheadings --output TYPE "$device")" ] || exit 1
  mkfs.ext4 -q "$device"
elif [ "$filesystem" != ext4 ]; then
  echo "Unsupported filesystem on dedicated volume" >&2
  exit 1
fi
uuid=$(blkid -s UUID -o value "$device")
[ -n "$uuid" ] || exit 1
install -d -m 0700 /var/lib/coinleaf
if ! grep -q "UUID=$uuid " /etc/fstab; then
  printf 'UUID=%s /var/lib/coinleaf ext4 defaults 0 2\n' "$uuid" >> /etc/fstab
fi
if ! mountpoint -q /var/lib/coinleaf; then
  mount /var/lib/coinleaf
fi
[ "$(findmnt -n -o UUID --target /var/lib/coinleaf)" = "$uuid" ] || exit 1
install -d -m 0750 /var/lib/coinleaf/postgres
install -d /etc/systemd/system/docker.service.d
cat > /etc/systemd/system/docker.service.d/coinleaf-data.conf <<'UNIT'
[Unit]
RequiresMountsFor=/var/lib/coinleaf
UNIT
systemctl daemon-reload
