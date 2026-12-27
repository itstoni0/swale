# This file imports an existing resource.

module "security_group-sg-0abc3333" {
  source                 = "git::https://github.com/terraform-aws-modules/terraform-aws-security-group.git?ref=v6.0.0"
  description            = "web tier"
  enable_exclusive_rules = false
  name                   = "web"
  region                 = "us-east-1"
  tags                   = { Name = "web" }
  use_name_prefix        = false
  vpc_id                 = "vpc-0abc1111"
}

import {
  to = module.security_group-sg-0abc3333.aws_security_group.this[0]
  id = "sg-0abc3333"
}
