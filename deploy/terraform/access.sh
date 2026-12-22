#!/usr/bin/env bash
# Administrator-only. Cognito emails the temporary password directly to the invitee.
set -euo pipefail
cd "$(dirname "$0")"
export LC_ALL=C AWS_PAGER=''
umask 077
fail() { echo "$*" >&2; exit 1; }
normalize() {
  local address=${1,,}
  local pattern='^[a-z0-9_+-]+([.][a-z0-9_+-]+)*@[a-z0-9]([a-z0-9-]*[a-z0-9])?([.][a-z0-9]([a-z0-9-]*[a-z0-9])?)*[.][a-z]{2,63}$'
  [[ ${#address} -le 254 && "$address" =~ $pattern && "$address" != -* ]] ||
    fail 'Invalid email address. Enter one ASCII email address without spaces or wildcards.'
  printf '%s\n' "$address"
}
require_real_domain() {
  local domain=${1##*@}
  case "$domain" in
    example|*.example|invalid|*.invalid|localhost|*.localhost|test|*.test|example.com|*.example.com|example.net|*.example.net|example.org|*.example.org)
      fail 'Reserved email domains cannot be admitted. Use an address with a real inbox.'
      ;;
  esac
}
[[ $# == 2 && $1 =~ ^(invite|resend|revoke)$ ]] ||
  fail 'Usage: ./access.sh invite|resend|revoke email'
email=$(normalize "$2")
if [[ $1 != revoke ]]; then
  require_real_domain "$email"
fi
pool=$(terraform output -raw cognito_user_pool_id)
region=$(terraform output -raw aws_region)
[[ $pool == "$region"_* ]] || fail 'Check Terraform pool and region outputs.'
args=(--region "$region" --user-pool-id "$pool" --username "$email")
profile=$(terraform output -raw cognito_profile)
if [[ -n $profile ]]; then args+=(--profile "$profile"); fi
if [[ $1 == revoke ]]; then
  aws cognito-idp admin-disable-user "${args[@]}"
  echo 'Disabled in Cognito. An existing Coinleaf session can last up to 30 minutes. To end all app sessions sooner, republish the release to rotate the proxy cookie key.'
else
  extra=()
  if [[ $1 == resend ]]; then extra+=(--message-action RESEND); fi
  aws cognito-idp admin-create-user "${args[@]}" --desired-delivery-mediums EMAIL \
    --user-attributes "Name=email,Value=$email" Name=email_verified,Value=true \
    "${extra[@]}" --query User.UserStatus --output text
fi
