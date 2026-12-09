# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-alb.git?ref=v10.5.1"
}

inputs = {
  create_security_group      = false
  drop_invalid_header_fields = false
  enable_deletion_protection = false
  internal                   = true
  load_balancer_type         = "application"
  name                       = "demo"
  region                     = "us-east-1"
  subnets                    = ["subnet-extra"]
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_lb.this[0]
  id = "arn:aws:elasticloadbalancing:us-east-1::loadbalancer/app/demo/abc"
}
EOT
}
