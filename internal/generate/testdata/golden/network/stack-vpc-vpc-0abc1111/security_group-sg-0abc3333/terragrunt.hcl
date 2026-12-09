# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-security-group.git?ref=v6.0.0"
}

inputs = {
  description            = "web tier"
  enable_exclusive_rules = false
  name                   = "web"
  region                 = "us-east-1"
  tags                   = { Name = "web" }
  use_name_prefix        = false
  vpc_id                 = "vpc-0abc1111"
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_security_group.this[0]
  id = "sg-0abc3333"
}
EOT
}
