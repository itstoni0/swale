# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-vpc.git?ref=v6.9.0"
}

inputs = {
  cidr                          = "10.1.0.0/16"
  enable_dns_hostnames          = false
  enable_dns_support            = true
  instance_tenancy              = "default"
  manage_default_network_acl    = false
  manage_default_route_table    = false
  manage_default_security_group = false
  region                        = "us-east-1"
  tags                          = { Name = "app" }
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_vpc.this[0]
  id = "vpc-0abc1111"
}
EOT
}
