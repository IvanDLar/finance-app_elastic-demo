terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.100"
    }
  }
}

variable "region" {
  default = "us-east-1"
}

variable "instance_type" {
  default = "t3.large"
}

variable "ssh_cidr" {
  description = "Single administrator public IPv4 address with a /32 suffix."
  type        = string
  validation {
    condition     = can(cidrnetmask(var.ssh_cidr)) && endswith(var.ssh_cidr, "/32")
    error_message = "Enter your public IPv4 address with /32."
  }
}

variable "web_cidr" {
  description = "IPv4 network that can open the demo."
  default     = "0.0.0.0/0"
}

provider "aws" {
  region = var.region
  default_tags {
    tags = { Project = "coinleaf" }
  }
}

data "aws_vpc" "default" {
  default = true
}

data "aws_subnets" "public" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.default.id]
  }
  filter {
    name   = "default-for-az"
    values = ["true"]
  }
}

data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"]
  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"]
  }
}

resource "aws_key_pair" "deploy" {
  key_name_prefix = "coinleaf-"
  public_key      = file("${path.module}/.ssh/coinleaf.pub")
}

resource "aws_security_group" "web" {
  name_prefix = "coinleaf-"
  vpc_id      = data.aws_vpc.default.id

  ingress {
    description = "Caddy HTTP"
    protocol    = "tcp"
    from_port   = 80
    to_port     = 80
    cidr_blocks = [var.web_cidr]
  }
  ingress {
    description = "Caddy HTTPS"
    protocol    = "tcp"
    from_port   = 443
    to_port     = 443
    cidr_blocks = [var.web_cidr]
  }
  ingress {
    description = "Deployment SSH"
    protocol    = "tcp"
    from_port   = 22
    to_port     = 22
    cidr_blocks = [var.ssh_cidr]
  }
  egress {
    protocol    = "-1"
    from_port   = 0
    to_port     = 0
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_instance" "app" {
  ami                         = data.aws_ami.ubuntu.id
  instance_type               = var.instance_type
  subnet_id                   = sort(data.aws_subnets.public.ids)[0]
  associate_public_ip_address = true
  vpc_security_group_ids      = [aws_security_group.web.id]
  key_name                    = aws_key_pair.deploy.key_name
  tags                        = { Name = "coinleaf" }

  metadata_options {
    http_tokens = "required"
  }

  root_block_device {
    volume_type = "gp3"
    volume_size = 40
    encrypted   = true
  }

  # Keep the existing databases when Canonical publishes a newer image.
  lifecycle {
    ignore_changes = [ami]
  }
}

resource "aws_eip" "web" {
  domain   = "vpc"
  instance = aws_instance.app.id
}

resource "terraform_data" "release" {
  triggers_replace = [
    aws_instance.app.id,
    aws_eip.web.public_ip,
    local.app_host,
    aws_cognito_user_pool_client.web.id,
    local.cognito_host,
    local.allowlist_hash,
    filesha256("${path.module}/access.sh"),
    filesha256("${path.module}/publish.sh"),
    filesha256("${path.module}/install.sh"),
    filesha256("${path.module}/../docker-compose.ec2.yml"),
    filesha256("${path.module}/../Caddyfile"),
    sha256(jsonencode({ for name in fileset("${path.module}/../auth", "**") : name => filesha256("${path.module}/../auth/${name}") })),
    filesha256("${path.module}/../../docker-compose.yml"),
    sha256(jsonencode({ for name in local.runtime_files : name => filesha256("${path.module}/../../${name}") })),
  ]

  depends_on = [aws_cognito_user_pool_ui_customization.web]

  lifecycle {
    precondition {
      condition     = local.allowlist_hash != ""
      error_message = "Create deploy/terraform/allowed-emails.txt, one address per line. An empty file denies everyone."
    }
  }

  provisioner "local-exec" {
    working_dir = path.module
    command     = "bash publish.sh"
    environment = {
      APP_HOST                     = local.app_host
      COGNITO_HOST                 = local.cognito_host
      COGNITO_LOGOUT_URL_ENCODED   = urlencode(local.logout_url)
      OAUTH2_PROXY_OIDC_ISSUER_URL = "https://${aws_cognito_user_pool.demo.endpoint}"
      OAUTH2_PROXY_CLIENT_ID       = aws_cognito_user_pool_client.web.id
      OAUTH2_PROXY_CLIENT_SECRET   = sensitive(aws_cognito_user_pool_client.web.client_secret)
      ALLOWLIST_SHA256             = local.allowlist_hash
      PUBLIC_IP                    = aws_eip.web.public_ip
      INSTANCE_ID                  = aws_instance.app.id
    }
  }
}

locals {
  sources = [for name in setunion(
    fileset("${path.module}/../../client", "app/**"),
    fileset("${path.module}/../../client", "public/**"),
    fileset("${path.module}/../../client", "*")
  ) : "client/${name}" if !startswith(name, ".env") && !endswith(name, ".tsbuildinfo")]
  runtime_files = concat(local.sources, flatten([
    for dir in ["services", "db", "observability"] : [
      for name in fileset("${path.module}/../../${dir}", "**") : "${dir}/${name}"
      if !startswith(basename(name), ".env")
    ]
  ]))
}

output "web_url" {
  value      = local.app_origin
  depends_on = [terraform_data.release]
}

output "instance_id" {
  value = aws_instance.app.id
}
