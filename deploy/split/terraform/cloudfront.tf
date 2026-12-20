data "aws_ec2_managed_prefix_list" "cloudfront" {
  count = var.use_aws_hostname && var.cloudfront_prefix_list_id == null ? 1 : 0
  name  = "com.amazonaws.global.cloudfront.origin-facing"
}

resource "aws_vpc_security_group_ingress_rule" "cloudfront" {
  count             = var.use_aws_hostname ? 1 : 0
  security_group_id = aws_security_group.alb.id
  prefix_list_id    = coalesce(var.cloudfront_prefix_list_id, one(data.aws_ec2_managed_prefix_list.cloudfront[*].id))
  ip_protocol       = "tcp"
  from_port         = 80
  to_port           = 80
}

resource "aws_cloudfront_vpc_origin" "app" {
  count = var.use_aws_hostname ? 1 : 0
  vpc_origin_endpoint_config {
    name                   = var.name
    arn                    = aws_lb.public.arn
    http_port              = 80
    https_port             = 443
    origin_protocol_policy = "http-only"
    origin_ssl_protocols {
      items    = ["TLSv1.2"]
      quantity = 1
    }
  }
  depends_on = [aws_lb_listener.http, aws_vpc_security_group_ingress_rule.cloudfront]
}

resource "aws_cloudfront_distribution" "app" {
  count           = var.use_aws_hostname ? 1 : 0
  enabled         = true
  comment         = var.name
  is_ipv6_enabled = false

  origin {
    domain_name = aws_lb.public.dns_name
    origin_id   = "coinleaf-app"
    vpc_origin_config {
      vpc_origin_id = aws_cloudfront_vpc_origin.app[0].id
    }
  }

  default_cache_behavior {
    allowed_methods          = ["GET", "HEAD", "OPTIONS", "PUT", "POST", "PATCH", "DELETE"]
    cached_methods           = ["GET", "HEAD"]
    target_origin_id         = "coinleaf-app"
    viewer_protocol_policy   = "redirect-to-https"
    cache_policy_id          = "4135ea2d-6df8-44a3-9df3-4b5a84be39ad" # CachingDisabled
    origin_request_policy_id = "216adef6-5c7f-47e4-b989-5492eafa07d3" # AllViewer
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    cloudfront_default_certificate = true
  }
}

output "app_https_url" {
  value = "https://${local.config.app_host}"
}
