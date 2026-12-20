# Elastic Agent deployment

The default `elastic_agent_deployment = "disabled"` leaves the existing
deployment unchanged. Supply a dedicated Secrets Manager ARN containing
`ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY` when enabling EDOT. Use a
writer key restricted to the destination. The instance retrieves the secret
at runtime. Terraform, SSM documents and user data contain only the ARN.

## Deployment modes

* `ssm` creates a Command document and State Manager association targeting
  `tag:Project = var.name`. Existing instances and newly registered instances
  receive the same installer without changing EC2 user data. The association
  reconciles every 30 minutes, one instance at a time, and stops on errors.
  Database hosts enable Docker metrics. App and Payments hosts initially
  collect host metrics only.
* `app_bootstrap` embeds the same installer in app launch-template user data.
  New app instances schedule EDOT after three successful local health checks
  on `http://127.0.0.1:8080/lb-health`. The installer runs in a transient
  systemd service with low CPU and I/O priority, a 25% CPU quota and a 384 MiB
  memory limit. It retries on failure after 60 seconds while the host remains
  up. The transient service does not survive reboot. If the host reboots
  before installation completes, rerun the saved
  `/opt/coinleaf/edot-app-bootstrap.sh` under the same resource limits or
  deploy through SSM. Once installed, the collector service is enabled
  persistently and starts on subsequent boots. Existing app instances
  change through the existing ASG instance refresh when Terraform applies the
  new launch template. Fixed hosts retain their user data. This mode keeps the
  secret access policies for all five roles so previously installed agents
  continue working. By itself it does not install EDOT on new fixed hosts.
* `elastic_agent_fixed_ssm = true` adds a separate State Manager association
  for the fixed Payments and database hosts. It can run alongside
  `app_bootstrap` and cannot be combined with project-wide `ssm`. It targets
  `tag:Name` values `${var.name}-payments`, `${var.name}-payments_db`,
  `${var.name}-users` and `${var.name}-money`. The command rejects the app
  role and any unknown role before installing. It reconciles every 30 minutes,
  one host at a time, and stops on errors.
* `disabled` with `elastic_agent_fixed_ssm = false` removes the Terraform-managed association and secret policies.
  First roll back installed agents using the installer on each host so they
  do not lose secret access while running.

For example, set these inputs in the appropriate environment configuration.

```hcl
elastic_agent_deployment = "app_bootstrap"
elastic_agent_fixed_ssm = true
elastic_agent_secret_arn = "arn:aws:secretsmanager:REGION:ACCOUNT:secret:PATH-SUFFIX"
# Set only when the secret uses a customer-managed KMS key.
elastic_agent_kms_key_arn = null
elastic_agent_docker_handoff = true
```

Verify host telemetry and Docker metrics in Elastic before setting
`elastic_agent_docker_handoff = true`. This switches app and Payments Docker
collection from the legacy sender after the installer verifies EDOT health.
Do not change this flag back after handoff. Disable or change the association
before using the installer's explicit `--rollback` operation on affected app
or Payments hosts, so it cannot immediately reinstall the agent. Review the
installer's rollback behavior before running it.

The fixed-host association has a separate lifecycle from app bootstrap.
Setting `elastic_agent_fixed_ssm = false` removes its document and association
and stops reconciliation on fixed hosts. It leaves installed services in
place. With `app_bootstrap` still enabled, the scoped secret policies remain
on all five roles. Replacements with the same fixed-host names receive the
installer while the association is enabled.

## Permissions and rollout

The deployment principal needs the existing scoped IAM role policy operations
(`iam:GetRolePolicy`, `iam:PutRolePolicy`, `iam:DeleteRolePolicy`) on the
five runtime roles. Each role receives `secretsmanager:GetSecretValue` for the
single dedicated ARN. A customer-managed key also needs `kms:Decrypt` on
that key and a compatible key policy. The role's permissions boundary must
allow these actions as well. The runtime SSM agent requires its normal
`AmazonSSMManagedInstanceCore` permissions, including
`ssm:ListAssociations` and `ssm:ListInstanceAssociations`.

For either SSM mode, the deployment principal additionally needs
`ssm:CreateDocument`, `ssm:UpdateDocument`, `ssm:UpdateDocumentDefaultVersion`,
`ssm:DescribeDocument`, `ssm:GetDocument`, `ssm:DeleteDocument`,
`ssm:CreateAssociation`, `ssm:UpdateAssociation`, `ssm:DescribeAssociation`,
`ssm:DeleteAssociation`, and the applicable tag operations
`ssm:AddTagsToResource`, `ssm:RemoveTagsFromResource` and
`ssm:ListTagsForResource`. Scope document access to
`arn:aws:ssm:REGION:ACCOUNT:document/NAME-elastic-agent` and association
access to the project's tagged association resources. Creation authorizes
both the document and association resource types. List APIs such as
`ssm:ListAssociations` require separate account-level read permission if
needed by operators or tooling. Check explicit denies and permissions
boundaries. See the [AWS authorization reference](https://docs.aws.amazon.com/service-authorization/latest/reference/list_ssm.html).

Fixed-host mode creates the document and association with
`Project = var.name` and `Purpose = elastic-agent-fixed` tags in the create
requests. For production, the document is named
`coinleaf-split-production-elastic-agent` and the target names are
`coinleaf-split-production-payments`, `coinleaf-split-production-payments_db`,
`coinleaf-split-production-users` and `coinleaf-split-production-money`.
Scope document permissions to that document and association permissions to
the tagged association. Create permissions must allow the requested
`Project=coinleaf-split-production` and `Purpose=elastic-agent-fixed` tags.
The existing runtime roles still require access to the dedicated secret.

Review the plan for fixed-instance replacement or unexpected launch-template
changes. Confirm association execution and host service health, then check
Elastic for the expected host and container data before enabling handoff.
If document creation is denied, `app_bootstrap` provides app-only automatic
startup without SSM document permissions. Review the resulting ASG refresh
in the plan. The installer needs outbound access to download the pinned EDOT
distribution and to reach the configured Elastic endpoint.
