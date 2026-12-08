# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/cluster?ref=v7.7.0"
}

inputs = {
  name   = "demo"
  region = "us-east-1"
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_ecs_cluster.this[0]
  id = "demo"
}
EOT
}
