# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_lb_target_group" "lb_target_group-app" {
  name        = "app"
  port        = 80
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = "vpc-a"
}

import {
  to = aws_lb_target_group.lb_target_group-app
  id = "arn:aws:elasticloadbalancing:us-east-1::targetgroup/demo/abc"
}
