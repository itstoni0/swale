# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_lb_listener" "this" {
  load_balancer_arn = "arn:aws:elasticloadbalancing:us-east-1::loadbalancer/app/demo/abc"
  port              = 80
  protocol          = "HTTP"
  default_action {
    type = "forward"
    target_group_arn = "arn:aws:elasticloadbalancing:us-east-1::targetgroup/demo/abc"
  }
}

import {
  to = aws_lb_listener.this
  id = "listener-a"
}
EOT
}
