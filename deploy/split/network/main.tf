terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 5.100" }
  }
}

variable "region" {
  type    = string
  default = "us-east-1"
}
variable "name" {
  type    = string
  default = "coinleaf-split-staging"
}
variable "vpc_cidr" {
  type    = string
  default = "10.80.0.0/16"
  validation {
    condition     = can(cidrhost(cidrsubnet(var.vpc_cidr, 8, 3), 22))
    error_message = "Supply a valid IPv4 CIDR with room for four subnets."
  }
}
variable "availability_zones" {
  type    = list(string)
  default = ["us-east-1a", "us-east-1b"]
  validation {
    condition     = length(var.availability_zones) == 2 && length(distinct(var.availability_zones)) == 2
    error_message = "Supply exactly two different availability zones."
  }
}
variable "nat_per_zone" {
  type    = bool
  default = false
}

provider "aws" {
  region = var.region
  default_tags {
    tags = { Project = var.name }
  }
}

locals {
  zones     = { for index, az in var.availability_zones : az => index }
  nat_zones = var.nat_per_zone ? local.zones : { (var.availability_zones[0]) = 0 }
}

resource "aws_vpc" "split" {
  cidr_block           = var.vpc_cidr
  enable_dns_support   = true
  enable_dns_hostnames = true
  tags                 = { Name = var.name }
}

resource "aws_internet_gateway" "split" {
  vpc_id = aws_vpc.split.id
}

resource "aws_subnet" "public" {
  for_each                = local.zones
  vpc_id                  = aws_vpc.split.id
  availability_zone       = each.key
  cidr_block              = cidrsubnet(var.vpc_cidr, 8, each.value)
  map_public_ip_on_launch = false
  tags                    = { Name = "${var.name}-public-${each.key}" }
}

resource "aws_subnet" "private" {
  for_each                = local.zones
  vpc_id                  = aws_vpc.split.id
  availability_zone       = each.key
  cidr_block              = cidrsubnet(var.vpc_cidr, 8, each.value + 2)
  map_public_ip_on_launch = false
  tags                    = { Name = "${var.name}-private-${each.key}" }
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.split.id
}
resource "aws_route" "internet" {
  route_table_id         = aws_route_table.public.id
  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = aws_internet_gateway.split.id
}
resource "aws_route_table_association" "public" {
  for_each       = local.zones
  subnet_id      = aws_subnet.public[each.key].id
  route_table_id = aws_route_table.public.id
}

resource "aws_eip" "nat" {
  for_each = local.nat_zones
  domain   = "vpc"
}
resource "aws_nat_gateway" "split" {
  for_each      = local.nat_zones
  allocation_id = aws_eip.nat[each.key].id
  subnet_id     = aws_subnet.public[each.key].id
  depends_on    = [aws_route.internet, aws_route_table_association.public]
}
resource "aws_route_table" "private" {
  for_each = local.zones
  vpc_id   = aws_vpc.split.id
}
resource "aws_route" "egress" {
  for_each               = local.zones
  route_table_id         = aws_route_table.private[each.key].id
  destination_cidr_block = "0.0.0.0/0"
  nat_gateway_id         = aws_nat_gateway.split[var.nat_per_zone ? each.key : var.availability_zones[0]].id
}
resource "aws_route_table_association" "private" {
  for_each       = local.zones
  subnet_id      = aws_subnet.private[each.key].id
  route_table_id = aws_route_table.private[each.key].id
}

output "vpc_id" {
  value = aws_vpc.split.id
}
output "public_subnet_ids" {
  value = [for az in var.availability_zones : aws_subnet.public[az].id]
}
output "private_subnet_ids" {
  value = [for az in var.availability_zones : aws_subnet.private[az].id]
}
output "fixed_hosts" {
  value = {
    for name, address in {
      payments    = { zone = 0, host = 20 }
      users       = { zone = 0, host = 21 }
      money       = { zone = 1, host = 21 }
      payments_db = { zone = 1, host = 22 }
      } : name => {
      subnet_id  = aws_subnet.private[var.availability_zones[address.zone]].id
      private_ip = cidrhost(aws_subnet.private[var.availability_zones[address.zone]].cidr_block, address.host)
    }
  }
}
