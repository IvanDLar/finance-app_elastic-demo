variable "cognito_profile" {
  description = "Optional AWS CLI profile for Cognito only. Leave empty to use the deployment credentials."
  type        = string
  default     = ""
}

data "aws_caller_identity" "deployment" {}

provider "aws" {
  alias               = "cognito"
  region              = var.region
  profile             = var.cognito_profile == "" ? null : var.cognito_profile
  allowed_account_ids = [data.aws_caller_identity.deployment.account_id]
  default_tags {
    tags = { Project = "coinleaf" }
  }
}

output "cognito_profile" {
  value = var.cognito_profile
}

variable "app_hostname" {
  description = "Optional lowercase DNS name pointing to the Elastic IP. Leave empty to use the IP certificate."
  type        = string
  default     = ""
  validation {
    condition = var.app_hostname == "" || (
      length(var.app_hostname) <= 253 &&
      can(regex("^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z]{2,63}$", var.app_hostname))
    )
    error_message = "Use a bare DNS hostname without port, scheme or path."
  }
}

locals {
  app_host       = var.app_hostname == "" ? aws_eip.web.public_ip : var.app_hostname
  app_origin     = "https://${local.app_host}"
  allowlist_hash = try(filesha256("${path.module}/allowed-emails.txt"), "")
  cognito_host   = "${aws_cognito_user_pool_domain.login.domain}.auth.${var.region}.amazoncognito.com"
  logout_url     = "https://${local.cognito_host}/logout?client_id=${aws_cognito_user_pool_client.web.id}&logout_uri=${urlencode("${local.app_origin}/signed-out")}"
}

resource "aws_cognito_user_pool" "demo" {
  provider                 = aws.cognito
  name                     = "coinleaf-demo"
  username_attributes      = ["email"]
  auto_verified_attributes = ["email"]

  username_configuration {
    case_sensitive = false
  }

  admin_create_user_config {
    allow_admin_create_user_only = true
    invite_message_template {
      email_subject = "Coinleaf demo invitation"
      email_message = "Open <a href=\"${local.app_origin}/sign-in\">Coinleaf</a> and sign in as {username} with temporary password {####}. Choose a new password within 7 days."
      sms_message   = "Your Coinleaf username is {username} and temporary password is {####}."
    }
  }

  account_recovery_setting {
    recovery_mechanism {
      name     = "verified_email"
      priority = 1
    }
  }

  password_policy {
    minimum_length                   = 14
    require_lowercase                = true
    require_numbers                  = true
    require_symbols                  = true
    require_uppercase                = true
    temporary_password_validity_days = 7
  }
}

resource "aws_cognito_user_pool_domain" "login" {
  provider              = aws.cognito
  managed_login_version = 1
  domain                = "coinleaf-${lower(substr(sha256(aws_cognito_user_pool.demo.id), 0, 24))}"
  user_pool_id          = aws_cognito_user_pool.demo.id
}

# Classic hosted UI branding is scoped to the existing OAuth client.
resource "aws_cognito_user_pool_ui_customization" "web" {
  provider     = aws.cognito
  user_pool_id = aws_cognito_user_pool_domain.login.user_pool_id
  client_id    = aws_cognito_user_pool_client.web.id
  css          = file("${path.module}/cognito-classic.css")
  image_file   = filebase64("${path.module}/../auth/coinleaf-logo.png")
}

resource "aws_cognito_user_pool_client" "web" {
  provider                             = aws.cognito
  name                                 = "coinleaf-oauth2-proxy"
  user_pool_id                         = aws_cognito_user_pool.demo.id
  generate_secret                      = true
  allowed_oauth_flows_user_pool_client = true
  allowed_oauth_flows                  = ["code"]
  allowed_oauth_scopes                 = ["openid", "email"]
  supported_identity_providers         = ["COGNITO"]
  callback_urls                        = ["${local.app_origin}/oauth2/callback"]
  logout_urls                          = ["${local.app_origin}/signed-out"]
  explicit_auth_flows                  = ["ALLOW_REFRESH_TOKEN_AUTH"]
  enable_token_revocation              = true
  prevent_user_existence_errors        = "ENABLED"
  read_attributes                      = ["email", "email_verified"]
  # Keep the email identity immutable through this client.
  write_attributes = ["name"]
}

output "cognito_user_pool_id" {
  value = aws_cognito_user_pool.demo.id
}

output "aws_region" {
  value = var.region
}

output "allowed_emails_sha256" {
  value      = local.allowlist_hash
  depends_on = [terraform_data.release]
}
