resource "aws_iam_role" "role" {
  for_each             = local.roles
  name_prefix          = "${var.name}-${each.key}-"
  permissions_boundary = var.runtime_permissions_boundary_arn
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "ec2.amazonaws.com" } }]
  })
}
resource "aws_iam_instance_profile" "role" {
  for_each    = local.roles
  name_prefix = "${var.name}-${each.key}-"
  role        = aws_iam_role.role[each.key].name
}
resource "aws_iam_role_policy_attachment" "ssm" {
  for_each   = local.roles
  role       = aws_iam_role.role[each.key].name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/AmazonSSMManagedInstanceCore"
}
resource "aws_iam_role_policy" "runtime" {
  for_each = local.roles
  role     = aws_iam_role.role[each.key].id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat([
      { Effect = "Allow", Action = ["s3:GetObjectVersion"], Resource = [local.release_arns[each.key]], Condition = { StringEquals = { "s3:VersionId" = local.releases[each.key].version_id } } },
      { Effect = "Allow", Action = ["secretsmanager:GetSecretValue"], Resource = [var.secret_arns[each.key]] },
      { Effect = "Allow", Action = ["ecr:GetAuthorizationToken"], Resource = ["*"] },
      {
        Effect   = "Allow"
        Action   = ["ecr:BatchCheckLayerAvailability", "ecr:GetDownloadUrlForLayer", "ecr:BatchGetImage"]
        Resource = distinct([for key, image in var.images : "arn:${data.aws_partition.current.partition}:ecr:${var.region}:${split(".", var.ecr_registry)[0]}:repository/${image.repository}" if contains(local.role_images[each.key], key)])
      }
      ], length(var.secret_kms_key_arns) > 0 ? [{
        Effect = "Allow", Action = ["kms:Decrypt"], Resource = var.secret_kms_key_arns
        }] : [], each.key == "app" ? [{
        Effect = "Allow", Action = ["sqs:SendMessage", "sqs:GetQueueAttributes", "sqs:GetQueueUrl"], Resource = [aws_sqs_queue.payments.arn]
        }] : [], each.key == "payments" ? [{
        Effect   = "Allow"
        Action   = ["sqs:SendMessage", "sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:ChangeMessageVisibility", "sqs:GetQueueAttributes", "sqs:GetQueueUrl"]
        Resource = [aws_sqs_queue.payments.arn]
    }] : [])
  })
}
resource "aws_iam_role" "backup" {
  name_prefix          = "${var.name}-backup-"
  permissions_boundary = var.backup_permissions_boundary_arn
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "backup.amazonaws.com" } }]
  })
}
resource "aws_iam_role_policy_attachment" "backup" {
  role       = aws_iam_role.backup.name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/service-role/AWSBackupServiceRolePolicyForBackup"
}
resource "aws_backup_vault" "db" {
  name = "${var.name}-db"
}
resource "aws_backup_plan" "db" {
  name = "${var.name}-db"
  rule {
    rule_name         = "daily"
    target_vault_name = aws_backup_vault.db.name
    schedule          = "cron(0 5 * * ? *)"
    lifecycle { delete_after = var.backup_retention_days }
  }
}
resource "aws_backup_selection" "db" {
  name         = "${var.name}-db"
  plan_id      = aws_backup_plan.db.id
  iam_role_arn = aws_iam_role.backup.arn
  resources    = [for volume in aws_ebs_volume.db : volume.arn]
  depends_on   = [aws_iam_role_policy_attachment.backup]
}
output "alb_dns_name" { value = aws_lb.public.dns_name }
output "alb_zone_id" { value = aws_lb.public.zone_id }
output "queue_url" { value = aws_sqs_queue.payments.url }
output "dlq_url" { value = aws_sqs_queue.dlq.url }
output "volume_ids" { value = { for key, volume in aws_ebs_volume.db : key => volume.id } }
output "instance_ids" { value = { for key, instance in aws_instance.fixed : key => instance.id } }
output "asg_name" { value = aws_autoscaling_group.app.name }
resource "aws_iam_role_policy" "backup_kms" {
  count = var.ebs_kms_key_arn == null ? 0 : 1
  role  = aws_iam_role.backup.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      { Effect = "Allow", Action = ["kms:Decrypt", "kms:DescribeKey", "kms:GenerateDataKey"], Resource = [var.ebs_kms_key_arn] },
      {
        Effect    = "Allow", Action = ["kms:CreateGrant"], Resource = [var.ebs_kms_key_arn]
        Condition = { Bool = { "kms:GrantIsForAWSResource" = "true" } }
      }
    ]
  })
}
