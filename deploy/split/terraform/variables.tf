variable "region" { type = string }
variable "name" {
  type    = string
  default = "coinleaf-split"
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,30}$", var.name))
    error_message = "Use a short lowercase deployment name."
  }
}
variable "vpc_id" { type = string }
variable "public_subnet_ids" {
  type = list(string)
  validation {
    condition     = length(distinct(var.public_subnet_ids)) == 2
    error_message = "Supply two distinct public subnets."
  }
}
variable "private_subnet_ids" {
  type = list(string)
  validation {
    condition     = length(distinct(var.private_subnet_ids)) == 2
    error_message = "Supply two distinct private subnets."
  }
}
variable "fixed_hosts" {
  description = "Private subnet and unused fixed IPv4 address for each dedicated host."
  type        = map(object({ subnet_id = string, private_ip = string }))
  validation {
    condition     = toset(keys(var.fixed_hosts)) == toset(["payments", "users", "money", "payments_db"])
    error_message = "Specify payments, users, money and payments_db."
  }
}
variable "private_zone" { type = string }
variable "use_aws_hostname" {
  description = "Use a CloudFront-managed HTTPS hostname and an internal ALB."
  type        = bool
  default     = false
}
variable "app_host" {
  type    = string
  default = null
  validation {
    condition     = var.app_host == null || can(regex("^([a-z0-9][a-z0-9-]*\\.)+[a-z]{2,63}$", var.app_host))
    error_message = "Supply a lowercase bare DNS hostname."
  }
}
variable "certificate_arn" {
  type    = string
  default = null
}
variable "ami_id" {
  type        = string
  description = "Operator x86_64 AMI with Docker, Compose v2, AWS CLI v2, Python 3, SSM agent, lsblk, blkid, wipefs and mkfs.ext4."
}
variable "app_instance_type" {
  type    = string
  default = "t3.small"
}
variable "payments_instance_type" {
  type    = string
  default = "t3.small"
}
variable "db_instance_type" {
  type    = string
  default = "t3.small"
}
variable "release" {
  type = object({ bucket = string, key = string, version_id = string, sha256 = string })
  validation {
    condition     = length(var.release.version_id) > 0 && can(regex("^[a-f0-9]{64}$", var.release.sha256))
    error_message = "Pin a versioned S3 object and its lowercase SHA-256."
  }
}
variable "ecr_registry" { type = string }
variable "images" {
  type = map(object({ repository = string, digest = string }))
  validation {
    condition = toset(keys(var.images)) == toset(["caddy", "oauth2_proxy", "client_ui", "external", "users", "money", "payments", "mock_stripe", "collector", "docker_metrics", "postgres"]) && alltrue([
      for image in values(var.images) : can(regex("^sha256:[a-f0-9]{64}$", image.digest)) && can(regex("^[a-z0-9][a-z0-9._/-]*$", image.repository))
    ])
    error_message = "Provide all required ECR repositories with immutable sha256 digests."
  }
}
variable "secret_arns" {
  type      = map(string)
  sensitive = true
  validation {
    condition     = toset(keys(var.secret_arns)) == toset(["app", "payments", "users", "money", "payments_db"])
    error_message = "Provide one secret ARN per host role."
  }
}
variable "secret_kms_key_arns" {
  type    = list(string)
  default = []
}
variable "db_volume_size_gib" {
  type    = number
  default = 30
}
variable "db_snapshot_ids" {
  type    = map(string)
  default = {}
  validation {
    condition     = alltrue([for key in keys(var.db_snapshot_ids) : contains(["users", "money", "payments_db"], key)])
    error_message = "Snapshot keys must identify database hosts."
  }
}
variable "ebs_kms_key_arn" {
  type    = string
  default = null
}
variable "backup_retention_days" {
  type    = number
  default = 35
}
variable "start_payments" {
  type    = bool
  default = false
}
variable "start_app" {
  type    = bool
  default = false
}
variable "database_release" {
  description = "Separately pinned release for database hosts."
  type        = object({ bucket = string, key = string, version_id = string, sha256 = string })
  validation {
    condition     = length(var.database_release.version_id) > 0 && can(regex("^[a-f0-9]{64}$", var.database_release.sha256))
    error_message = "Pin a versioned database release and its lowercase SHA-256."
  }
}
variable "payments_release" {
  description = "Separately pinned release for the Payments host."
  type        = object({ bucket = string, key = string, version_id = string, sha256 = string })
  validation {
    condition     = length(var.payments_release.version_id) > 0 && can(regex("^[a-f0-9]{64}$", var.payments_release.sha256))
    error_message = "Pin a versioned Payments release and its lowercase SHA-256."
  }
}

variable "runtime_permissions_boundary_arn" {
  description = "Administrator-controlled IAM boundary for generated EC2 service roles."
  type        = string
  default     = null
}
variable "backup_permissions_boundary_arn" {
  description = "Administrator-controlled IAM boundary for the generated AWS Backup role."
  type        = string
  default     = null
}

variable "cloudfront_prefix_list_id" {
  description = "Regional CloudFront origin-facing AWS managed prefix list ID. If omitted, Terraform discovers it."
  type        = string
  default     = null
  validation {
    condition     = var.cloudfront_prefix_list_id == null || can(regex("^pl-[a-f0-9]+$", var.cloudfront_prefix_list_id))
    error_message = "Supply an EC2 managed prefix list ID."
  }
}

variable "elastic_agent_deployment" {
  description = "Deploy EDOT via SSM to project instances, or bootstrap only new app instances."
  type        = string
  default     = "disabled"
  validation {
    condition     = contains(["disabled", "ssm", "app_bootstrap"], var.elastic_agent_deployment)
    error_message = "Choose disabled, ssm, or app_bootstrap."
  }
}

variable "elastic_agent_secret_arn" {
  description = "Dedicated Secrets Manager secret containing ELASTIC_OTLP_ENDPOINT and ELASTIC_OTLP_API_KEY. Its value never enters Terraform."
  type        = string
  default     = null
  validation {
    condition     = var.elastic_agent_secret_arn == null || can(regex("^arn:[a-z0-9-]+:secretsmanager:[a-z0-9-]+:[0-9]{12}:secret:[A-Za-z0-9/_+=.@-]+$", var.elastic_agent_secret_arn))
    error_message = "Supply a complete Secrets Manager secret ARN."
  }
}

variable "elastic_agent_kms_key_arn" {
  description = "Optional customer-managed KMS key ARN for the dedicated EDOT secret."
  type        = string
  default     = null
}

variable "elastic_agent_docker_handoff" {
  description = "Move app and Payments Docker metrics from the legacy collector to EDOT after EDOT starts."
  type        = bool
  default     = false
}

variable "elastic_agent_environment" {
  description = "Deployment environment recorded on EDOT host metrics."
  type        = string
  default     = "production"
  validation {
    condition     = can(regex("^[a-zA-Z0-9_-]+$", var.elastic_agent_environment))
    error_message = "Use letters, digits, underscores or hyphens for the environment."
  }
}

variable "elastic_agent_fixed_ssm" {
  description = "Manage EDOT on fixed Payments and database hosts through a dedicated SSM association."
  type        = bool
  default     = false
}
