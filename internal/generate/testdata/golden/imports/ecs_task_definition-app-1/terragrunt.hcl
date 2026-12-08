# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_ecs_task_definition" "this" {
  container_definitions = "[{\"name\":\"app\",\"image\":\"app:v1\"}]"
  family                = "app"
}

import {
  to = aws_ecs_task_definition.this
  id = "task-app"
}
EOT
}
