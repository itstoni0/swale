# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/service?ref=v7.7.0"
}

inputs = {
  create_iam_role                    = false
  create_infrastructure_iam_role     = false
  create_security_group              = false
  create_task_definition             = false
  create_task_exec_iam_role          = false
  create_task_exec_policy            = false
  create_tasks_iam_role              = false
  deployment_maximum_percent         = 200
  deployment_minimum_healthy_percent = 50
  enable_autoscaling                 = false
  enable_ecs_managed_tags            = false
  force_new_deployment               = false
  load_balancer = {
    "arn:aws:elasticloadbalancing:us-east-1::targetgroup/demo/abc" = { target_group_arn = "arn:aws:elasticloadbalancing:us-east-1::targetgroup/demo/abc", container_name = "app", container_port = 80 }
  }
  name = "app"
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_ecs_service.this[0]
  id = "cluster/app"
}
EOT
}
