# Generated unit.
# This unit imports an existing resource.
# The unit also imports the resources that the module creates for it.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/cluster?ref=v7.7.0"
}

inputs = {
  cluster_capacity_providers       = ["FARGATE"]
  configuration                    = null
  create_cloudwatch_log_group      = false
  create_infrastructure_iam_role   = false
  create_node_iam_instance_profile = false
  create_security_group            = false
  create_task_exec_policy          = false
  default_capacity_provider_strategy = {
    FARGATE = { base = 0, weight = 1 }
  }
  name    = "demo"
  region  = "us-east-1"
  setting = [{ name = "containerInsights", value = "disabled" }]
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_ecs_cluster.this[0]
  id = "demo"
}

import {
  to = aws_ecs_cluster_capacity_providers.this[0]
  id = "demo"
}
EOT
}
