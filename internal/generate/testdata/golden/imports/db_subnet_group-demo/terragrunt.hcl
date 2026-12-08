# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_subnet_group?ref=v7.2.2"
}

inputs = {
  description     = "database subnets"
  name            = "demo"
  region          = "us-east-1"
  subnet_ids      = ["subnet-extra"]
  use_name_prefix = false
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_db_subnet_group.this[0]
  id = "demo"
}
EOT
}
