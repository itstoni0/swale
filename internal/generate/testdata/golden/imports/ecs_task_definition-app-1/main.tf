# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_ecs_task_definition" "ecs_task_definition-app-1" {
  container_definitions    = "[{\"name\":\"app\",\"image\":\"app:v1\"}]"
  family                   = "app"
  requires_compatibilities = ["FARGATE"]
}

import {
  to = aws_ecs_task_definition.ecs_task_definition-app-1
  id = "task-app"
}
