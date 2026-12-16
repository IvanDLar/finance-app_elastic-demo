#!/usr/bin/env bash
set -Eeuo pipefail

# Provision one Amazon Linux 2023 EC2 host and deploy this repository with Docker Compose.
# Required variables are KEY_NAME and SSH_KEY_PATH. Set REPO_URL and DEPLOY_REF when
# deploying a private fork or a branch that is not the current local branch.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
AWS_REGION="${AWS_REGION:-${AWS_DEFAULT_REGION:-}}"
INSTANCE_NAME="${INSTANCE_NAME:-finance-app}"
INSTANCE_TYPE="${INSTANCE_TYPE:-t3.large}"
SSH_USER="${SSH_USER:-ec2-user}"
KEY_NAME="${KEY_NAME:-}"
SSH_KEY_PATH="${SSH_KEY_PATH:-}"
SSH_CIDR="${SSH_CIDR:-}"
REPO_URL="${REPO_URL:-$(git -C "$ROOT_DIR" config --get remote.origin.url || true)}"
DEPLOY_REF="${DEPLOY_REF:-$(git -C "$ROOT_DIR" branch --show-current)}"
DEPLOY_ENV_FILE="${DEPLOY_ENV_FILE:-$ROOT_DIR/.env}"
INSTANCE_ID="${INSTANCE_ID:-}"
SSH_OPTIONS=(-o StrictHostKeyChecking=accept-new -o ConnectTimeout=10)

die() { printf 'error: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "required command not found: $1"; }

need aws
need ssh
need scp
need git
need curl
[[ -n "$AWS_REGION" ]] || die 'set AWS_REGION, for example us-east-1'
[[ -n "$KEY_NAME" ]] || die 'set KEY_NAME to an existing EC2 key pair'
[[ -f "$SSH_KEY_PATH" ]] || die 'set SSH_KEY_PATH to the matching private key file'
[[ -n "$REPO_URL" ]] || die 'set REPO_URL or configure origin in the local repository'
[[ -n "$DEPLOY_REF" ]] || die 'set DEPLOY_REF to a pushed branch or tag'

export AWS_PAGER=""
AWS=(aws --region "$AWS_REGION")
SSH=(ssh "${SSH_OPTIONS[@]}" -i "$SSH_KEY_PATH")
SCP=(scp "${SSH_OPTIONS[@]}" -i "$SSH_KEY_PATH")

if [[ -z "$SSH_CIDR" ]]; then
  PUBLIC_SSH_IP="$(curl -fsS --max-time 5 https://checkip.amazonaws.com 2>/dev/null | tr -d '[:space:]' || true)"
  [[ "$PUBLIC_SSH_IP" =~ ^[0-9.]+$ ]] || die 'set SSH_CIDR, for example 203.0.113.10/32'
  SSH_CIDR="$PUBLIC_SSH_IP/32"
fi

AMI_ID="$("${AWS[@]}" ssm get-parameter --name /aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64 --query Parameter.Value --output text)"
VPC_ID="$("${AWS[@]}" ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)"
[[ "$VPC_ID" != "None" && -n "$VPC_ID" ]] || die 'no default VPC found in AWS_REGION'
SUBNET_ID="$("${AWS[@]}" ec2 describe-subnets --filters Name=vpc-id,Values="$VPC_ID" Name=default-for-az,Values=true --query 'Subnets[0].SubnetId' --output text)"
[[ "$SUBNET_ID" != "None" && -n "$SUBNET_ID" ]] || die 'no default subnet found in the default VPC'

SG_NAME="${INSTANCE_NAME}-sg"
SG_ID="$("${AWS[@]}" ec2 describe-security-groups --filters Name=group-name,Values="$SG_NAME" Name=vpc-id,Values="$VPC_ID" --query 'SecurityGroups[0].GroupId' --output text)"
if [[ "$SG_ID" == "None" || -z "$SG_ID" ]]; then
  SG_ID="$("${AWS[@]}" ec2 create-security-group --group-name "$SG_NAME" --description "${INSTANCE_NAME} web host" --vpc-id "$VPC_ID" --query GroupId --output text)"
fi
"${AWS[@]}" ec2 authorize-security-group-ingress --group-id "$SG_ID" --protocol tcp --port 22 --cidr "$SSH_CIDR" 2>/dev/null || true
"${AWS[@]}" ec2 authorize-security-group-ingress --group-id "$SG_ID" --protocol tcp --port 80 --cidr 0.0.0.0/0 2>/dev/null || true

if [[ -z "$INSTANCE_ID" ]]; then
  USER_DATA="$(mktemp)"
  ENV_FILE=""
  trap 'rm -f "$USER_DATA" "$ENV_FILE"' EXIT
  cat >"$USER_DATA" <<'CLOUD_INIT'
#cloud-config
package_update: true
packages:
  - docker
  - git
runcmd:
  - systemctl enable --now docker
  - dnf install -y docker-compose-plugin || true
  - usermod -aG docker ec2-user
  - mkdir -p /opt/finance-app
  - chown ec2-user:ec2-user /opt/finance-app
  - touch /opt/finance-app/.cloud-init-ready
CLOUD_INIT
  INSTANCE_ID="$("${AWS[@]}" ec2 run-instances --image-id "$AMI_ID" --instance-type "$INSTANCE_TYPE" --key-name "$KEY_NAME" --security-group-ids "$SG_ID" --subnet-id "$SUBNET_ID" --user-data "file://$USER_DATA" --tag-specifications "ResourceType=instance,Tags=[{Key=Name,Value=$INSTANCE_NAME}]" --query 'Instances[0].InstanceId' --output text)"
  printf 'created instance %s\n' "$INSTANCE_ID"
  "${AWS[@]}" ec2 wait instance-running --instance-ids "$INSTANCE_ID"
fi

PUBLIC_IP="$("${AWS[@]}" ec2 describe-instances --instance-ids "$INSTANCE_ID" --query 'Reservations[0].Instances[0].PublicIpAddress' --output text)"
[[ "$PUBLIC_IP" != "None" && -n "$PUBLIC_IP" ]] || die 'instance has no public IPv4 address. Associate an Elastic IP or set INSTANCE_ID again.'
REMOTE="${SSH_USER}@${PUBLIC_IP}"
printf 'waiting for SSH and Docker Compose on %s\n' "$PUBLIC_IP"
for attempt in $(seq 1 60); do
  if "${SSH[@]}" "$REMOTE" 'test -f /opt/finance-app/.cloud-init-ready && docker compose version >/dev/null 2>&1'; then break; fi
  [[ "$attempt" == 60 ]] && die 'EC2 bootstrap did not finish. Check cloud-init logs in /var/log/cloud-init-output.log.'
  sleep 5
done

ENV_FILE="$(mktemp)"
if [[ -f "$DEPLOY_ENV_FILE" ]]; then cp "$DEPLOY_ENV_FILE" "$ENV_FILE"; fi
cat >>"$ENV_FILE" <<EOF
NEXT_PUBLIC_API_BASE_URL=/api
NEXT_PUBLIC_OTEL_TRACES_ENDPOINT=/v1/traces
CLIENT_ORIGIN=http://${PUBLIC_IP}
EOF
"${SCP[@]}" "$ENV_FILE" "$REMOTE:/opt/finance-app/.env"

"${SSH[@]}" "$REMOTE" "REPO_URL=$(printf '%q' "$REPO_URL") DEPLOY_REF=$(printf '%q' "$DEPLOY_REF") bash -s" <<'REMOTE_SCRIPT'
set -Eeuo pipefail
cd /opt/finance-app
if [[ ! -d .git ]]; then
  git clone --branch "$DEPLOY_REF" --depth 1 "$REPO_URL" .
else
  git fetch --depth 1 origin "$DEPLOY_REF"
  git checkout -B "$DEPLOY_REF" "origin/$DEPLOY_REF"
fi
docker compose -f docker-compose.yml -f deploy/docker-compose.ec2.yml up -d --build --remove-orphans
docker compose -f docker-compose.yml -f deploy/docker-compose.ec2.yml ps
REMOTE_SCRIPT

printf '\nDeployment complete\n'
printf 'Web app: http://%s\n' "$PUBLIC_IP"
printf 'SSH: ssh -i %q %s@%s\n' "$SSH_KEY_PATH" "$SSH_USER" "$PUBLIC_IP"
printf 'Logs: ssh -i %q %s@%s "cd /opt/finance-app && docker compose logs --tail 60"\n' "$SSH_KEY_PATH" "$SSH_USER" "$PUBLIC_IP"
