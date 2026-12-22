#!/usr/bin/env bash
# EC2 launch-template user data. Replace these values before publishing.
set -euo pipefail
exec > >(tee -a /var/log/elastic-partner-bootstrap.log) 2>&1
AWS_REGION=us-east-1
PACKAGE_S3_URI=s3://YOUR-PRIVATE-BUCKET/partner/elastic-agent-ec2.tar.gz
PACKAGE_SHA256=REPLACE_WITH_PACKAGE_SHA256
MANAGED_OTLP_ENDPOINT=https://YOUR-PROJECT.ingest.YOUR-REGION.gcp.elastic.cloud:443
WRITER_SECRET_ARN=arn:aws:secretsmanager:us-east-1:123456789012:secret:YOUR-SECRET
# Optional Java systemd service. Set both values to enable auto-instrumentation.
# Review existing JVM options before enabling. Set RESTART_JAVA=true only if a
# restart during bootstrap is acceptable.
JAVA_UNIT=
JAVA_SERVICE_NAME=
# Set true and provide the existing value only if JAVA_TOOL_OPTIONS must be kept.
# User data is visible through EC2 metadata. Never put secrets in these values.
JAVA_OPTIONS_SUPPLIED=false
JAVA_EXISTING_OPTIONS=
RESTART_JAVA=false

# The persistent oneshot retries failures and runs again after reboot. No API key
# is included in user data. The instance role reads it from Secrets Manager.
install -d -m 0700 /etc/elastic-partner-bootstrap
{
  printf 'AWS_REGION=%q\n' "$AWS_REGION"
  printf 'PACKAGE_S3_URI=%q\n' "$PACKAGE_S3_URI"
  printf 'PACKAGE_SHA256=%q\n' "$PACKAGE_SHA256"
  printf 'MANAGED_OTLP_ENDPOINT=%q\n' "$MANAGED_OTLP_ENDPOINT"
  printf 'WRITER_SECRET_ARN=%q\n' "$WRITER_SECRET_ARN"
  printf 'JAVA_UNIT=%q\n' "$JAVA_UNIT"
  printf 'JAVA_SERVICE_NAME=%q\n' "$JAVA_SERVICE_NAME"
  printf 'JAVA_OPTIONS_SUPPLIED=%q\n' "$JAVA_OPTIONS_SUPPLIED"
  printf 'JAVA_EXISTING_OPTIONS=%q\n' "$JAVA_EXISTING_OPTIONS"
  printf 'RESTART_JAVA=%q\n' "$RESTART_JAVA"
} > /etc/elastic-partner-bootstrap/settings.env
chmod 0600 /etc/elastic-partner-bootstrap/settings.env
cat > /usr/local/sbin/elastic-partner-bootstrap <<'BOOTSTRAP'
#!/usr/bin/env bash
set -euo pipefail
source /etc/elastic-partner-bootstrap/settings.env
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
aws s3 cp "$PACKAGE_S3_URI" "$work/package.tar.gz" --region "$AWS_REGION"
printf '%s  %s\n' "$PACKAGE_SHA256" "$work/package.tar.gz" | sha256sum --check --status
tar -xzf "$work/package.tar.gz" -C "$work"
args=(--region "$AWS_REGION" --endpoint "$MANAGED_OTLP_ENDPOINT"
  --secret-arn "$WRITER_SECRET_ARN" --environment production
  --log-glob '/var/log/syslog' --log-glob '/var/log/messages')
if [[ -n $JAVA_UNIT || -n $JAVA_SERVICE_NAME ]]; then
  args+=(--java-unit "$JAVA_UNIT" --java-service-name "$JAVA_SERVICE_NAME")
  if [[ $JAVA_OPTIONS_SUPPLIED == true ]]; then args+=(--java-existing-options "$JAVA_EXISTING_OPTIONS"); fi
  if [[ $RESTART_JAVA == true ]]; then args+=(--restart-java); fi
fi
bash "$work/elastic-agent-ec2/install.sh" "${args[@]}"
BOOTSTRAP
chmod 0700 /usr/local/sbin/elastic-partner-bootstrap
cat > /etc/systemd/system/elastic-partner-bootstrap.service <<'UNIT'
[Unit]
Description=Install Elastic OpenTelemetry collector
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/elastic-partner-bootstrap
Restart=on-failure
RestartSec=60
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now elastic-partner-bootstrap.service
