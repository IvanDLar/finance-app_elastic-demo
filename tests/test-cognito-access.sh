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
  aws_region) echo "${TEST_REGION:-us-east-1}" ;;
  cognito_user_pool_id) echo "${TEST_POOL:-us-east-1_example}" ;;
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
}
no_aws_calls() {
  [[ ! -e calls ]]
}
apply_allowlist() {
  sha256sum allowed-emails.txt | cut -d' ' -f1 > applied
}
deny render
touch allowed-emails.txt
[[ $(./access.sh render) == nobody@coinleaf.invalid ]]
deny invite nobody@coinleaf.invalid
deny invite user@example.com
deny render extra
no_aws_calls

# Use synthetic domains in the CLI double without contacting AWS.
printf 'User+demo@Coinleaf-Testrun.COM\r\nother@Coinleaf-Testrun.COM' > allowed-emails.txt
[[ $(./access.sh render) == $'user+demo@coinleaf-testrun.com\nother@coinleaf-testrun.com' ]]
deny invite user+demo@coinleaf-testrun.com
apply_allowlist
deny invite 'user+demo@coinleaf-testrunXcom'
deny invite 'user+demo@coinleaf-testrun.com.evil'
deny invite $'user+demo@coinleaf-testrun.com\nattacker@coinleaf-testrun.com'
no_aws_calls
./access.sh invite User+demo@coinleaf-testrun.com
grep -Fq 'admin-create-user --region us-east-1 --user-pool-id us-east-1_example --username user+demo@coinleaf-testrun.com --desired-delivery-mediums EMAIL' calls
grep -Fq 'Name=email,Value=user+demo@coinleaf-testrun.com Name=email_verified,Value=true' calls
if grep -q -- '--profile\|--temporary-password' calls; then exit 1; fi

export TEST_PROFILE=demo-identity
./access.sh invite other@coinleaf-testrun.com
./access.sh resend other@coinleaf-testrun.com
[[ $(grep -c -- '--profile demo-identity' calls) == 2 ]]
grep -Fq -- '--message-action RESEND' calls
mv calls successful-calls

# Every reserved domain is rejected by render, invite and resend.
for domain in example invalid localhost test example.com sub.example.net example.org sub.example.com; do
  printf 'person@%s\n' "$domain" > allowed-emails.txt
  apply_allowlist
  deny render
  deny invite "person@$domain"
  deny resend "person@$domain"
done
printf '*@coinleaf-testrun.com\n' > allowed-emails.txt
apply_allowlist
deny render
deny invite other@coinleaf-testrun.com
no_aws_calls

# Disabling a legacy placeholder remains possible after removing it from the list.
: > allowed-emails.txt
./access.sh revoke dummy@example.test
grep -Fq 'admin-disable-user --region us-east-1 --user-pool-id us-east-1_example --username dummy@example.test' calls
grep -Fq -- '--profile demo-identity' calls
rm calls
TEST_POOL=eu-west-1_example deny revoke dummy@example.test
no_aws_calls
echo 'Cognito allowlist and invitation checks passed.'
