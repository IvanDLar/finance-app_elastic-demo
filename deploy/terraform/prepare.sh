#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
umask 077
mkdir -p .ssh
if [[ ! -f .ssh/coinleaf ]]; then
  ssh-keygen -q -t ed25519 -N '' -f .ssh/coinleaf
fi
if [[ ! -f terraform.tfvars ]]; then
  ip=$(curl -4fsS --max-time 10 https://checkip.amazonaws.com)
  [[ "$ip" =~ ^[0-9.]+$ ]]
  printf 'ssh_cidr = "%s/32"\n' "$ip" > terraform.tfvars
fi
echo 'Review terraform.tfvars before running terraform plan.'
