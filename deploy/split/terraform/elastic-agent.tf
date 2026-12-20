locals {
  elastic_agent_enabled = var.elastic_agent_deployment != "disabled" || var.elastic_agent_fixed_ssm
  elastic_agent_roles   = var.elastic_agent_deployment != "disabled" ? local.roles : var.elastic_agent_fixed_ssm ? setsubtract(local.roles, toset(["app"])) : toset([])
  elastic_agent_assets = local.elastic_agent_enabled ? {
    for name in ["install.sh", "host.yml", "docker.yml", "coinleaf-edot.service", "runtime.py"] :
    name => base64gzip(file("${path.module}/../infra-agent/${name}"))
  } : {}
  elastic_agent_command = local.elastic_agent_enabled ? templatefile("${path.module}/elastic-agent-command.sh.tftpl", {
    assets         = local.elastic_agent_assets
    region         = var.region
    secret_arn     = coalesce(var.elastic_agent_secret_arn, "UNCONFIGURED")
    docker_handoff = var.elastic_agent_docker_handoff
    environment    = var.elastic_agent_environment
  }) : ""

  # Keep the app-bootstrap command byte-for-byte unchanged. This guard applies
  # only to the fixed-host association, even if an unexpected target is tagged.
  elastic_agent_fixed_command = <<-SCRIPT
    #!/bin/bash
    set -euo pipefail
    for attempt in $(seq 1 120); do
      if [ -s /etc/coinleaf/config.json ]; then break; fi
      sleep 5
    done
    [ -s /etc/coinleaf/config.json ] || { echo "Coinleaf configuration unavailable" >&2; exit 1; }
    role=$(python3 -c 'import json; print(json.load(open("/etc/coinleaf/config.json"))["role"])')
    case "$role" in
      payments|users|money|payments_db) ;;
      *) echo "Fixed-host association refuses this role" >&2; exit 1 ;;
    esac
    ${local.elastic_agent_command}
  SCRIPT
}

resource "aws_iam_role_policy" "elastic_agent" {
  name     = "${var.name}-elastic-agent"
  for_each = local.elastic_agent_roles
  role     = aws_iam_role.role[each.key].id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat([
      { Effect = "Allow", Action = ["secretsmanager:GetSecretValue"], Resource = [var.elastic_agent_secret_arn] }
      ], var.elastic_agent_kms_key_arn == null ? [] : [{
        Effect = "Allow", Action = ["kms:Decrypt"], Resource = [var.elastic_agent_kms_key_arn]
    }])
  })
  lifecycle {
    precondition {
      condition     = var.elastic_agent_secret_arn != null
      error_message = "Set the dedicated Elastic Agent secret ARN when deployment is enabled."
    }
  }
}

resource "aws_ssm_document" "elastic_agent" {
  count           = var.elastic_agent_deployment == "ssm" || var.elastic_agent_fixed_ssm ? 1 : 0
  name            = "${var.name}-elastic-agent"
  document_type   = "Command"
  document_format = "JSON"
  tags = var.elastic_agent_fixed_ssm ? {
    Project = var.name
    Purpose = "elastic-agent-fixed"
  } : {}
  lifecycle {
    precondition {
      condition     = !(var.elastic_agent_fixed_ssm && var.elastic_agent_deployment == "ssm")
      error_message = "Choose either the project-wide SSM association or the fixed-host association."
    }
  }
  content = jsonencode({
    schemaVersion = "2.2"
    description   = "Install or reconcile the Coinleaf Elastic Distribution of OpenTelemetry collector"
    mainSteps = [{
      action = "aws:runShellScript"
      name   = "installElasticAgent"
      inputs = { runCommand = ["printf '%s' '${base64gzip(var.elastic_agent_fixed_ssm ? local.elastic_agent_fixed_command : local.elastic_agent_command)}' | base64 -d | gzip -d | bash"] }
    }]
  })
}

resource "aws_ssm_association" "elastic_agent" {
  count               = var.elastic_agent_deployment == "ssm" || var.elastic_agent_fixed_ssm ? 1 : 0
  name                = aws_ssm_document.elastic_agent[0].name
  document_version    = aws_ssm_document.elastic_agent[0].latest_version
  association_name    = "${var.name}-elastic-agent"
  schedule_expression = "rate(30 minutes)"
  max_concurrency     = "1"
  max_errors          = "0"
  tags = var.elastic_agent_fixed_ssm ? {
    Project = var.name
    Purpose = "elastic-agent-fixed"
  } : {}
  targets {
    key = var.elastic_agent_fixed_ssm ? "tag:Name" : "tag:Project"
    values = var.elastic_agent_fixed_ssm ? [
      "${var.name}-payments", "${var.name}-payments_db", "${var.name}-users", "${var.name}-money"
    ] : [var.name]
  }
  depends_on = [aws_iam_role_policy.elastic_agent]
}
