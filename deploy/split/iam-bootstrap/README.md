# Configure the Coinleaf staging CLI profile

These documents target account `122114398812` in `us-east-1`. The source
identity is the existing `acme-eks-deploye` IAM user in the local `default`
profile. If the administrator wants a different source, change the Principal
in `trust.json` and use that source profile below. The documents do not contain
credentials. Authenticate with your administrator's existing CLI profile.

## Administrator setup

Use the following commands from this directory. Replace `aws-admin` with an
existing profile authorized to manage IAM. Confirm the account before the
create commands. These are one-time commands for a new role and policies.
If an object already exists, review it before updating or attaching it.

```bash
export IAM_ADMIN=aws-admin
aws sts get-caller-identity --profile "$IAM_ADMIN"

aws iam create-policy --profile "$IAM_ADMIN" \
  --policy-name CoinleafSplitStagingRuntimeBoundary \
  --policy-document file://runtime-boundary.json

aws iam create-role --profile "$IAM_ADMIN" \
  --role-name CoinleafSplitStagingDeploy \
  --assume-role-policy-document file://trust.json

for part in compute data iam; do
  aws iam create-policy --profile "$IAM_ADMIN" \
    --policy-name "CoinleafSplitStagingDeploy-$part" \
    --policy-document "file://deploy-$part.json"
  aws iam attach-role-policy --profile "$IAM_ADMIN" \
    --role-name CoinleafSplitStagingDeploy \
    --policy-arn "arn:aws:iam::122114398812:policy/CoinleafSplitStagingDeploy-$part"
done

aws iam put-user-policy --profile "$IAM_ADMIN" \
  --user-name acme-eks-deploye \
  --policy-name AssumeCoinleafSplitStagingDeploy \
  --policy-document file://assume-role.json
```

For the IAM console, paste `trust.json` under **Trust relationships**. Create
the other JSON documents as named policies, attach the three `deploy-*.json`
policies to the deploy role, and add `assume-role.json` as an inline policy to
the source IAM user. The runtime boundary is referenced by Terraform. Do not
attach it as an additional grant to the deploy role. These policies grant
regional infrastructure creation capabilities and account-level CloudFront
and Route 53 API access. Use a separate staging AWS account if you need hard
isolation from production at the account boundary.

Attach [backup-vault-access.json](backup-vault-access.json) as an inline
policy on the deploy role when it creates the staging backup vault.
AWS requires Backup Storage and KMS access even with its managed Backup key.
An administrator can also create the staging vault and import it into the
workload Terraform state before the apply.

## Configure the local profile

```bash
aws configure set role_arn arn:aws:iam::122114398812:role/CoinleafSplitStagingDeploy --profile coinleaf-staging
aws configure set source_profile default --profile coinleaf-staging
aws configure set role_session_name coinleaf-staging-deploy --profile coinleaf-staging
aws configure set region us-east-1 --profile coinleaf-staging
aws sts get-caller-identity --profile coinleaf-staging
aws cloudfront list-distributions --profile coinleaf-staging --query DistributionList.Quantity
aws sqs list-queues --profile coinleaf-staging --queue-name-prefix coinleaf-split-staging
```

The identity should be
`arn:aws:sts::122114398812:assumed-role/CoinleafSplitStagingDeploy/coinleaf-staging-deploy`.
If administrator policy requires MFA or federated access, use the approved
source profile and configure MFA on that profile or on the role profile.

## Matching Terraform inputs

Set `name = "coinleaf-split-staging"`, `use_aws_hostname = true` and:

```hcl
runtime_permissions_boundary_arn = "arn:aws:iam::122114398812:policy/CoinleafSplitStagingRuntimeBoundary"
backup_permissions_boundary_arn = "arn:aws:iam::aws:policy/service-role/AWSBackupServiceRolePolicyForBackup"
```

Use bucket `coinleaf-split-staging-122114398812-us-east-1`, with versioned
release objects under `releases/` and Terraform keys under `state/`.
Use `COINLEAF_ECR_PREFIX=coinleaf/staging` when publishing images. Name
Secrets Manager secrets under `coinleaf/split/staging/`. These documents assume
AWS-managed encryption keys. Customer-managed keys need separate key policies
and grants. The existing Cognito management role or an administrator must
handle changes to existing OAuth clients and all production cutover actions.

The initial validation uses a new staging OAuth client. Production has its
own approval and access scope, after staging, restore, and rollback gates pass.
