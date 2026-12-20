# Coinleaf split AWS infrastructure

The independent Terraform root is `deploy/split/terraform`. The legacy root remains unchanged. This module creates billable resources when applied. No resources are provisioned by preparing or validating the files.

## Prerequisites

- An existing VPC with DNS support and hostnames enabled, two public ALB subnets in different AZs, and two private subnets in different AZs. Private subnets need NAT or appropriate VPC endpoints and egress to Elastic OTLP and Elasticsearch. Supply unused fixed IPv4 addresses inside their selected private subnets. The fixed hosts have no public IPs or inbound SSH.
- An issued regional ACM certificate for the canonical staging hostname. Manage the public DNS alias to the module's ALB outputs in the existing DNS zone. The private Route 53 zone is created and associated with the VPC.
- An operator-maintained x86_64 Ubuntu AMI with Docker enabled, Compose v2, AWS CLI v2, Python 3, SSM Agent enabled, and util-linux, e2fsprogs and standard shell tools. Use an unmodified Docker data directory without pre-existing containers. The AMI root device must be `/dev/sda1`. Private instances need SSM, ECR API and DKR, S3 and Secrets Manager connectivity.
- A versioned S3 release bucket and private ECR repositories named `coinleaf/<image-key>`. Use immutable ECR tags and restrict publishing rights. Release archives use S3-managed encryption. If the bucket uses a customer-managed KMS key, extend the role's decrypt permission and key policy before deployment.
- Five Secrets Manager JSON secrets in the deployment region. Provide their ARNs to Terraform. Keep values in Secrets Manager and out of Terraform inputs, source, user data and logs. For customer-managed Secrets Manager keys, set `secret_kms_key_arns` and authorize the instance roles in the key policies. For a customer-managed EBS key, set `ebs_kms_key_arn` and authorize EC2 and AWS Backup in its key policy.

For the deployment identity in account 122114398812, see the
[staging IAM policies and CLI profile setup](../deploy/split/iam-bootstrap/README.md).
Use the staging artifact and ECR prefixes described there when deploying
with that scoped role.

## Secret contracts

The `app` secret contains `OAUTH2_PROXY_CLIENT_ID`, `OAUTH2_PROXY_CLIENT_SECRET`, `OAUTH2_PROXY_COOKIE_SECRET`, `OAUTH2_PROXY_OIDC_ISSUER_URL`, `COGNITO_HOST`, `USERS_DATABASE_URL`, `MONEY_DATABASE_URL`, `ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY`. Optional fields are `COINLEAF_ADMIN_EMAIL`, `ELASTICSEARCH_URL` and `ELASTICSEARCH_API_KEY`. Use the same cookie secret on every app replica. Use the Cognito hosted-domain hostname without a scheme. Configure the staging OAuth client with `https://<app_host>/oauth2/callback` and `https://<app_host>/signed-out`, authorization code with PKCE, verified email and the openid/email scopes. Keep existing production callbacks available during staging.

The `payments` secret contains `DATABASE_URL`, `ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY`. The `users`, `money` and `payments_db` secrets each contain a distinct `POSTGRES_PASSWORD`. Build the matching application connection strings with the same credentials, URL-encoding reserved characters. Use private DNS names `users.<private_zone>`, `money.<private_zone>` and `payments-db.<private_zone>`, respectively, on port 5432 with the matching database and user names. PostgreSQL traffic in this example uses private networking and `sslmode=disable`. Add PostgreSQL TLS and certificate verification if required by the deployment's security policy.

## Prepare and validate

Build and publish only from an approved clean revision on an authorized build machine. The helper pushes images to pre-created ECR repositories and writes the digest map. It builds the UI with Cognito enabled and same-origin API and OTLP paths.

```sh
bash deploy/split/build-publish-images.sh us-east-1 ACCOUNT.dkr.ecr.us-east-1.amazonaws.com RELEASE images.tfvars.json
python3 deploy/split/package-release.py coinleaf-release.tar.gz
sha256sum coinleaf-release.tar.gz
aws s3api put-object --bucket VERSIONED_BUCKET --key coinleaf/app.tar.gz --body coinleaf-release.tar.gz --query VersionId --output text
```

Upload and pin independently for app, Payments and database releases. Initially the same archive can serve all three. Set the object version ID and SHA-256 for each. Updating a role's pinned archive or image digests replaces its hosts. Keep `database_release` and the PostgreSQL digest unchanged for ordinary application releases. Review every replacement in the plan.

Use the example in `deploy/split/examples/staging.tfvars.example` to prepare a private `staging.tfvars`. Keep the generated image map and actual tfvars outside version control. Use a separate encrypted, access-controlled Terraform state and locking. For example, add a partial S3 backend in a local `backend_override.tf` and initialize with a unique key and `use_lockfile=true` on Terraform 1.10 or newer. Never reuse the legacy state key. The default local backend is suitable only for local validation until a secure state backend is configured.

```hcl
terraform {
  backend "s3" {}
}
```

```sh
terraform -chdir=deploy/split/terraform init -backend-config=backend.hcl
terraform -chdir=deploy/split/terraform fmt -check
terraform -chdir=deploy/split/terraform validate
terraform -chdir=deploy/split/terraform plan -var-file=/secure/staging.tfvars -var-file=/secure/images.tfvars.json
```

The backend configuration needs a dedicated bucket, key and region, encryption and locking. Review the plan and costs before any authorized apply. The module does not manage public DNS or Cognito. Its initial staging configuration leaves app and Payments processes disabled. The ASG still has two private hosts, using EC2 health checks until the app is enabled.

## Staging and migration

1. Apply only after independent review and authorization. Confirm SSM connectivity to every host. Database hosts mount their dedicated encrypted EBS volumes by volume ID and filesystem UUID. New blank devices are formatted once. Unknown signatures and unsupported filesystems fail closed. Docker requires the mount on subsequent boots. EBS volumes have Terraform `prevent_destroy` and independent daily AWS Backup recovery points.
2. For a fresh demo, Users and Money initialize from the canonical SQL scripts on an empty volume. Payments creates its schema on application startup. For migration, restore full consistent logical dumps into freshly recreated databases with correct owners and privileges. The PostgreSQL initialization scripts run only on an empty data directory. Restore into a clean database after removing the seeded database, using an authorized administrative session. Preserve all schemas, data, sequences and ownership. Verify counts, constraints, ownership and application migration versions.
3. Keep the old stack available while staging. Before a production migration, stop checkout admission and drain the Kafka group, stop writers and renewal, confirm no in-flight work, and take final consistent dumps. Never run old and new Payments consumers or renewal workers against active writes at the same time.
4. Enable `start_payments` in a separate reviewed apply. Verify the dedicated Payments host, database connectivity, queue access and provider health. Then enable `start_app` in a separate reviewed apply. Verify both ALB targets, authenticated sessions across targets, API 401s, profiles, checkout pending and terminal outcomes, idempotency and redelivery. Exercise the shared checkout controls from both targets. Keep a Store tab open while recording browser-to-gateway-to-SQS-to-Payments traces, and verify the five-minute severe ramp and correlated Payments logs.
5. Exercise target loss and ASG scaling. Check queue age, DLQ depth, Docker Stats, traces and logs. Confirm only the ALB is public. Switch public DNS and Cognito settings only after staging and migration sign-off. Cutover and actual AWS validation remain separate authorized activities.

Before writes resume, rollback can return traffic to the old stack. After writes resume, freeze writes, reconcile SQS and database changes, then restore or reverse-migrate before reopening the old stack. Retain old resources and backups until reconciliation and sign-off.

## Operations

Use SSM Session Manager. Inspect `systemctl status coinleaf`, `journalctl -u coinleaf`, `cloud-init status` and Docker container status. Compose overrides are in root-only `/run/coinleaf`; avoid printing them or container environments. Rotate secrets through Secrets Manager and restart the service in a coordinated window. PostgreSQL password rotation also requires changing the database role password and application URLs. Shared cookie-secret rotation invalidates existing sessions.

Daily AWS Backup recovery points are crash-consistent EBS backups. Rehearse restoration to fresh volumes and use consistent PostgreSQL logical dumps for application-level migration. Snapshot IDs can be supplied through `db_snapshot_ids` when creating new protected volumes. Database and Payments hosts remain single points of failure. The application tier has two to four hosts and CPU target tracking at 60% with a 180-second warmup.

The dedicated Docker Stats collector alone receives the Docker socket. A read-only socket bind still grants powerful Docker API access. Restrict host and image administration accordingly. The separate OTLP receiver has no Docker socket. App and Payments containers use IMDSv2 with hop limit 2 for their instance roles. Database instances use hop limit 1.

The ALB checks Caddy, the local gateway process and the local UI. Shared database and Payments outages are monitored separately to avoid replacing every app host during a shared dependency outage. The ALB terminates TLS and reaches Caddy over private HTTP. Security groups restrict Caddy to the ALB, Payments to app hosts, and each database to its authorized tier.

## AWS-assigned hostname

To deploy without buying or controlling a domain, set `use_aws_hostname = true`
and leave `app_host` and `certificate_arn` unset. The deployment uses CloudFront's
default HTTPS hostname and a private ALB origin. Configure the VPC with an
internet gateway attached and IPv4 capacity in both private subnets for
CloudFront-managed network interfaces. The private ALB listens on HTTP and
accepts the CloudFront origin-facing prefix list. CloudFront uses the
CachingDisabled policy and forwards viewer headers, cookies, methods and
query strings. Do not replace it with a caching policy for authenticated traffic.

Apply initially with `start_app = false` and `start_payments = false`.
Read the generated address with `terraform output -raw app_https_url`,
register the Cognito client callbacks and logout URL on it, and configure
the matching role secrets. Enable Payments and then the app as described
above. Use separate state and a separate distribution for production.
The current IP-based production address can only move to the AWS-assigned
hostname via a redirect or by clients adopting the new URL. Plan the redirect
after migration and leave the original endpoint available for rollback.

[AWS CloudFront private VPC origins](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/private-content-vpc-origins.html)

If no suitable VPC exists, use the separate `deploy/split/network` root and
its outputs for the workload root. Keep networking state separate. The
staging default creates one NAT gateway shared across both private subnets.
Set `nat_per_zone = true` for production to avoid a single zonal egress
dependency. Check the CIDR against account network plans before applying.
