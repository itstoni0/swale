# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_lb_listener" "lb_listener-listener-a" {
  load_balancer_arn = "arn:aws:elasticloadbalancing:us-east-1::loadbalancer/app/demo/abc"
  port              = 80
  protocol          = "HTTP"

  default_action {
    type             = "forward"
    target_group_arn = "arn:aws:elasticloadbalancing:us-east-1::targetgroup/demo/abc"
  }
}

import {
  to = aws_lb_listener.lb_listener-listener-a
  id = "listener-a"
}
