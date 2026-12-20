locals {
  elastic_agent_enabled = var.elastic_agent_deployment != "disabled"
  elastic_agent_roles   = local.elastic_agent_enabled ? local.roles : toset([])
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
  count           = var.elastic_agent_deployment == "ssm" ? 1 : 0
  name            = "${var.name}-elastic-agent"
  document_type   = "Command"
  document_format = "JSON"
  content = jsonencode({
    schemaVersion = "2.2"
    description   = "Install or reconcile the Coinleaf Elastic Distribution of OpenTelemetry collector"
    mainSteps = [{
      action = "aws:runShellScript"
      name   = "installElasticAgent"
      inputs = { runCommand = ["printf '%s' '${base64gzip(local.elastic_agent_command)}' | base64 -d | gzip -d | bash"] }
    }]
  })
}

resource "aws_ssm_association" "elastic_agent" {
  count               = var.elastic_agent_deployment == "ssm" ? 1 : 0
  name                = aws_ssm_document.elastic_agent[0].name
  document_version    = aws_ssm_document.elastic_agent[0].latest_version
  association_name    = "${var.name}-elastic-agent"
  schedule_expression = "rate(30 minutes)"
  max_concurrency     = "1"
  max_errors          = "0"
  targets {
    key    = "tag:Project"
    values = [var.name]
  }
  depends_on = [aws_iam_role_policy.elastic_agent]
}
