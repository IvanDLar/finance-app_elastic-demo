#!/usr/bin/env bash
# Isolated CLI doubles only. No credentials, remote state or AWS connection required.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp deploy/terraform/access.sh "$tmp"
cd "$tmp"
cat > terraform <<'STUB'
#!/usr/bin/env bash
case "$3" in
  allowed_emails_sha256) cat applied ;;
  cognito_profile) echo "${TEST_PROFILE:-}" ;;
  aws_region) echo us-east-1 ;;
  cognito_user_pool_id) echo us-east-1_example ;;
  *) exit 2 ;;
esac
STUB
cat > aws <<'STUB'
#!/usr/bin/env bash
echo "$*" >> calls
STUB
chmod +x terraform aws
export PATH="$tmp:$PATH"
deny() {
  if ./access.sh "$@" > /dev/null 2>&1; then
    echo "Expected rejection for $1" >&2
    exit 1
  fi
  [[ ! -e calls ]]
}
deny render
touch allowed-emails.txt
[[ $(./access.sh render) == nobody@coinleaf.invalid ]]
deny invite nobody@coinleaf.invalid
deny invite user@example.com
printf 'User+demo@Example.COM\r\nother@example.com' > allowed-emails.txt
[[ $(./access.sh render) == $'user+demo@example.com\nother@example.com' ]]
deny invite user+demo@example.com
sha256sum allowed-emails.txt | cut -d' ' -f1 > applied
deny invite 'user+demo@exampleXcom'
deny invite 'user+demo@example.com.evil'
deny invite $'user+demo@example.com\nattacker@example.com'
./access.sh invite User+demo@example.com
grep -Fq 'admin-create-user --region us-east-1 --user-pool-id us-east-1_example --username user+demo@example.com --desired-delivery-mediums EMAIL' calls
! grep -q -- '--profile' calls
export TEST_PROFILE=demo-identity
./access.sh invite other@example.com
./access.sh resend other@example.com
[[ $(grep -c -- '--profile demo-identity' calls) == 2 ]]
grep -Fq -- '--message-action RESEND' calls
mv calls successful-calls
printf '\n*@example.com\n' >> allowed-emails.txt
sha256sum allowed-emails.txt | cut -d' ' -f1 > applied
deny render
deny invite other@example.com
: > allowed-emails.txt
./access.sh revoke other@example.com
grep -Fq 'admin-disable-user' calls
grep -Fq -- '--profile demo-identity' calls
echo 'Cognito allowlist and invitation checks passed.'
