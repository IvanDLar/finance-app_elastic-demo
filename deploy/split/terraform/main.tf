terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 5.100" }
  }
}
provider "aws" {
  region = var.region
  default_tags {
    tags = { Project = var.name }
  }
}
data "aws_subnet" "public" {
  for_each = toset(var.public_subnet_ids)
  id       = each.value
}
data "aws_subnet" "private" {
  for_each = toset(concat(var.private_subnet_ids, [for host in values(var.fixed_hosts) : host.subnet_id]))
  id       = each.value
}
data "aws_partition" "current" {}
locals {
  db_names     = toset(["users", "money", "payments_db"])
  roles        = toset(["app", "payments", "users", "money", "payments_db"])
  images       = { for key, image in var.images : key => "${var.ecr_registry}/${image.repository}@${image.digest}" }
  releases     = { for role in local.roles : role => contains(local.db_names, role) ? var.database_release : role == "payments" ? var.payments_release : var.release }
  release_arns = { for role, release in local.releases : role => "arn:${data.aws_partition.current.partition}:s3:::${release.bucket}/${release.key}" }
  role_images = {
    app         = ["caddy", "oauth2_proxy", "client_ui", "external", "users", "money", "collector", "docker_metrics"]
    payments    = ["payments", "mock_stripe", "collector", "docker_metrics"]
    users       = ["postgres"]
    money       = ["postgres"]
    payments_db = ["postgres"]
  }
  config = {
    region       = var.region
    app_host     = var.use_aws_hostname ? one(aws_cloudfront_distribution.app[*].domain_name) : var.app_host
    private_zone = var.private_zone
    queue_url    = aws_sqs_queue.payments.url
    registry     = var.ecr_registry
    images       = local.images
  }
}
resource "aws_security_group" "alb" {
  name_prefix = "${var.name}-alb-"
  vpc_id      = var.vpc_id
  egress {
    protocol    = "-1"
    from_port   = 0
    to_port     = 0
    cidr_blocks = ["0.0.0.0/0"]
  }
  lifecycle {
    precondition {
      condition     = alltrue([for subnet in data.aws_subnet.public : subnet.vpc_id == var.vpc_id]) && length(distinct([for subnet in data.aws_subnet.public : subnet.availability_zone])) == 2
      error_message = "ALB subnets must belong to the VPC and span two zones."
    }
  }
}
resource "aws_security_group" "app" {
  name_prefix = "${var.name}-app-"
  vpc_id      = var.vpc_id
  egress {
    protocol    = "-1"
    from_port   = 0
    to_port     = 0
    cidr_blocks = ["0.0.0.0/0"]
  }
  lifecycle {
    precondition {
      condition     = alltrue([for subnet in data.aws_subnet.private : subnet.vpc_id == var.vpc_id]) && length(distinct([for id in var.private_subnet_ids : data.aws_subnet.private[id].availability_zone])) == 2
      error_message = "Private subnets must belong to the VPC and span two zones."
    }
  }
}
resource "aws_security_group" "fixed" {
  for_each    = var.fixed_hosts
  name_prefix = "${var.name}-${each.key}-"
  vpc_id      = var.vpc_id
  egress {
    protocol    = "-1"
    from_port   = 0
    to_port     = 0
    cidr_blocks = ["0.0.0.0/0"]
  }
}
resource "aws_vpc_security_group_ingress_rule" "public" {
  for_each          = var.use_aws_hostname ? toset([]) : toset(["80", "443"])
  security_group_id = aws_security_group.alb.id
  ip_protocol       = "tcp"
  from_port         = tonumber(each.key)
  to_port           = tonumber(each.key)
  cidr_ipv4         = "0.0.0.0/0"
}
resource "aws_vpc_security_group_ingress_rule" "alb_app" {
  security_group_id            = aws_security_group.app.id
  referenced_security_group_id = aws_security_group.alb.id
  ip_protocol                  = "tcp"
  from_port                    = 8080
  to_port                      = 8080
}
resource "aws_vpc_security_group_ingress_rule" "app_payments" {
  security_group_id            = aws_security_group.fixed["payments"].id
  referenced_security_group_id = aws_security_group.app.id
  ip_protocol                  = "tcp"
  from_port                    = 8083
  to_port                      = 8083
}
resource "aws_vpc_security_group_ingress_rule" "database" {
  for_each                     = local.db_names
  security_group_id            = aws_security_group.fixed[each.key].id
  referenced_security_group_id = each.key == "payments_db" ? aws_security_group.fixed["payments"].id : aws_security_group.app.id
  ip_protocol                  = "tcp"
  from_port                    = 5432
  to_port                      = 5432
}
resource "aws_lb" "public" {
  name_prefix                = "cl-"
  internal                   = var.use_aws_hostname
  load_balancer_type         = "application"
  security_groups            = [aws_security_group.alb.id]
  subnets                    = var.use_aws_hostname ? var.private_subnet_ids : var.public_subnet_ids
  drop_invalid_header_fields = true
  lifecycle {
    precondition {
      condition     = var.use_aws_hostname || (var.app_host != null && var.certificate_arn != null)
      error_message = "Supply a DNS hostname and regional ACM certificate or select use_aws_hostname."
    }
  }
}
resource "aws_lb_target_group" "app" {
  name_prefix = "cl-"
  port        = 8080
  protocol    = "HTTP"
  vpc_id      = var.vpc_id
  target_type = "instance"
  health_check {
    path                = "/lb-health"
    matcher             = "200"
    interval            = 30
    healthy_threshold   = 2
    unhealthy_threshold = 3
  }
}
resource "aws_lb_listener" "http" {
  load_balancer_arn = aws_lb.public.arn
  port              = 80
  protocol          = "HTTP"
  default_action {
    type             = var.use_aws_hostname ? "forward" : "redirect"
    target_group_arn = var.use_aws_hostname ? aws_lb_target_group.app.arn : null
    dynamic "redirect" {
      for_each = var.use_aws_hostname ? [] : [true]
      content {
        port        = "443"
        protocol    = "HTTPS"
        status_code = "HTTP_301"
      }
    }
  }
}
resource "aws_lb_listener" "https" {
  count             = var.use_aws_hostname ? 0 : 1
  load_balancer_arn = aws_lb.public.arn
  port              = 443
  protocol          = "HTTPS"
  certificate_arn   = var.certificate_arn
  ssl_policy        = "ELBSecurityPolicy-TLS13-1-2-2021-06"
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.app.arn
  }
}
resource "aws_sqs_queue" "dlq" {
  name                      = "${var.name}-payments-dlq.fifo"
  fifo_queue                = true
  message_retention_seconds = 1209600
  sqs_managed_sse_enabled   = true
}
resource "aws_sqs_queue" "payments" {
  name                        = "${var.name}-payments.fifo"
  fifo_queue                  = true
  content_based_deduplication = false
  visibility_timeout_seconds  = 120
  receive_wait_time_seconds   = 20
  message_retention_seconds   = 345600
  sqs_managed_sse_enabled     = true
  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.dlq.arn
    maxReceiveCount     = 5
  })
}
resource "aws_sqs_queue_redrive_allow_policy" "dlq" {
  queue_url = aws_sqs_queue.dlq.url
  redrive_allow_policy = jsonencode({
    redrivePermission = "byQueue"
    sourceQueueArns   = [aws_sqs_queue.payments.arn]
  })
}
resource "aws_route53_zone" "private" {
  name = var.private_zone
  vpc { vpc_id = var.vpc_id }
}
resource "aws_route53_record" "fixed" {
  for_each = var.fixed_hosts
  zone_id  = aws_route53_zone.private.zone_id
  name     = "${replace(each.key, "_", "-")}.${var.private_zone}"
  type     = "A"
  ttl      = 30
  records  = [each.value.private_ip]
}
resource "aws_ebs_volume" "db" {
  for_each          = local.db_names
  availability_zone = data.aws_subnet.private[var.fixed_hosts[each.key].subnet_id].availability_zone
  size              = var.db_volume_size_gib
  type              = "gp3"
  encrypted         = true
  kms_key_id        = var.ebs_kms_key_arn
  snapshot_id       = lookup(var.db_snapshot_ids, each.key, null)
  tags              = { Name = "${var.name}-${each.key}-data", Backup = var.name }
  lifecycle { prevent_destroy = true }
}
resource "aws_volume_attachment" "db" {
  for_each                       = local.db_names
  device_name                    = "/dev/sdf"
  volume_id                      = aws_ebs_volume.db[each.key].id
  instance_id                    = aws_instance.fixed[each.key].id
  stop_instance_before_detaching = true
}
resource "aws_instance" "fixed" {
  for_each                    = var.fixed_hosts
  ami                         = var.ami_id
  instance_type               = each.key == "payments" ? var.payments_instance_type : var.db_instance_type
  subnet_id                   = each.value.subnet_id
  private_ip                  = each.value.private_ip
  associate_public_ip_address = false
  vpc_security_group_ids      = [aws_security_group.fixed[each.key].id]
  iam_instance_profile        = aws_iam_instance_profile.role[each.key].name
  user_data = templatefile("${path.module}/bootstrap.sh.tftpl", {
    config = base64encode(jsonencode(merge(local.config, {
      role       = each.key
      enabled    = each.key == "payments" ? var.start_payments : true
      secret_arn = var.secret_arns[each.key]
      release    = local.releases[each.key]
      images     = { for key in local.role_images[each.key] : key => local.images[key] }
      queue_url  = each.key == "payments" ? aws_sqs_queue.payments.url : ""
      volume_id  = contains(local.db_names, each.key) ? aws_ebs_volume.db[each.key].id : ""
    })))
  })
  depends_on                  = [aws_iam_role_policy.runtime, aws_iam_role_policy_attachment.ssm, aws_route53_record.fixed]
  user_data_replace_on_change = true
  metadata_options {
    http_tokens                 = "required"
    http_put_response_hop_limit = each.key == "payments" ? 2 : 1
  }
  root_block_device {
    encrypted   = true
    volume_type = "gp3"
    volume_size = 20
  }
  tags = { Name = "${var.name}-${each.key}" }
}
resource "aws_launch_template" "app" {
  name_prefix   = "${var.name}-app-"
  image_id      = var.ami_id
  instance_type = var.app_instance_type
  network_interfaces {
    associate_public_ip_address = false
    security_groups             = [aws_security_group.app.id]
  }
  iam_instance_profile {
    name = aws_iam_instance_profile.role["app"].name
  }
  dynamic "tag_specifications" {
    for_each = toset(["instance", "volume"])
    content {
      resource_type = tag_specifications.value
      tags          = { Project = var.name }
    }
  }
  metadata_options {
    http_tokens                 = "required"
    http_put_response_hop_limit = 2
  }
  block_device_mappings {
    device_name = "/dev/sda1"
    ebs {
      encrypted   = true
      volume_type = "gp3"
      volume_size = 20
    }
  }
  user_data = base64encode(local.app_user_data)
  lifecycle {
    precondition {
      condition     = length(local.app_user_data) <= 16384
      error_message = "App bootstrap exceeds the EC2 16 KiB user-data limit."
    }
  }
}
resource "aws_autoscaling_group" "app" {
  name_prefix               = "${var.name}-app-"
  depends_on                = [aws_iam_role_policy.runtime, aws_iam_role_policy.elastic_agent, aws_iam_role_policy_attachment.ssm, aws_route53_record.fixed]
  min_size                  = 2
  desired_capacity          = 2
  max_size                  = 4
  vpc_zone_identifier       = var.private_subnet_ids
  target_group_arns         = [aws_lb_target_group.app.arn]
  health_check_type         = var.start_app ? "ELB" : "EC2"
  health_check_grace_period = 300
  launch_template {
    id      = aws_launch_template.app.id
    version = aws_launch_template.app.latest_version
  }
  instance_refresh {
    strategy = "Rolling"
    preferences {
      min_healthy_percentage = var.elastic_agent_deployment == "app_bootstrap" ? 100 : 50
      max_healthy_percentage = var.elastic_agent_deployment == "app_bootstrap" ? 150 : null
      instance_warmup        = 180
    }
  }
  lifecycle {
    ignore_changes = [desired_capacity]
    precondition {
      condition     = !var.start_app || var.start_payments
      error_message = "Enable Payments before the app fleet."
    }
  }
  tag {
    key                 = "Name"
    value               = "${var.name}-app"
    propagate_at_launch = true
  }
}
resource "aws_autoscaling_policy" "cpu" {
  name                      = "${var.name}-cpu"
  autoscaling_group_name    = aws_autoscaling_group.app.name
  policy_type               = "TargetTrackingScaling"
  estimated_instance_warmup = 180
  target_tracking_configuration {
    predefined_metric_specification {
      predefined_metric_type = "ASGAverageCPUUtilization"
    }
    target_value = 60
  }
}

locals {
  app_user_data = join("\n", compact([templatefile("${path.module}/bootstrap.sh.tftpl", {
    config = base64encode(jsonencode(merge(local.config, {
      role       = "app"
      enabled    = var.start_app
      secret_arn = var.secret_arns["app"]
      release    = local.releases["app"]
      images     = { for key in local.role_images["app"] : key => local.images[key] }
      volume_id  = ""
    })))
    }), var.elastic_agent_deployment == "app_bootstrap" ? templatefile("${path.module}/elastic-agent-app-bootstrap.sh.tftpl", {
    command = base64gzip(local.elastic_agent_command)
  }) : ""]))
}
