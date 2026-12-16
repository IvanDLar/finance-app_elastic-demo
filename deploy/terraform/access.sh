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
  [[ ${#address} -le 254 && "$address" =~ $pattern && "$address" != *.invalid && "$address" != -* ]] ||
    fail 'Invalid email address. Use a single ASCII email per line, without spaces, wildcards or comments.'
  printf '%s\n' "$address"
}
allowlist() {
  local address count=0
  [[ -f allowed-emails.txt && -r allowed-emails.txt ]] || fail 'Missing allowed-emails.txt'
  while IFS= read -r address || [[ -n $address ]]; do
    address=${address%$'\r'}
    [[ -n $address ]] || continue
    normalize "$address"
    ((count+=1))
  done < allowed-emails.txt
  # oauth2-proxy needs a non-empty file. This reserved address cannot be invited.
  if (( ! count )); then echo 'nobody@coinleaf.invalid'; fi
}

if [[ ${1:-} == render ]]; then allowlist; exit 0; fi
[[ $# == 2 && $1 =~ ^(invite|resend|revoke)$ ]] ||
  fail 'Usage: ./access.sh invite|resend|revoke email'
email=$(normalize "$2")
if [[ $1 != revoke ]]; then
  allowed=$(allowlist)
  grep -Fqx -- "$email" <<< "$allowed" || fail 'Email is not allowlisted.'
  [[ $(sha256sum allowed-emails.txt | cut -d' ' -f1) == "$(terraform output -raw allowed_emails_sha256)" ]] ||
    fail 'Apply the current allowlist with Terraform before inviting users.'
fi
pool=$(terraform output -raw cognito_user_pool_id)
region=$(terraform output -raw aws_region)
[[ $pool == "$region"_* ]] || fail 'Check Terraform pool and region outputs.'
args=(--region "$region" --user-pool-id "$pool" --username "$email")
profile=$(terraform output -raw cognito_profile)
if [[ -n $profile ]]; then args+=(--profile "$profile"); fi
if [[ $1 == revoke ]]; then
  aws cognito-idp admin-disable-user "${args[@]}"
  echo 'Disabled in Cognito. Remove this email from allowed-emails.txt and apply Terraform to invalidate existing proxy sessions.'
else
  extra=()
  if [[ $1 == resend ]]; then extra+=(--message-action RESEND); fi
  aws cognito-idp admin-create-user "${args[@]}" --desired-delivery-mediums EMAIL \
    --user-attributes "Name=email,Value=$email" Name=email_verified,Value=true \
    "${extra[@]}" --query User.UserStatus --output text
fi
