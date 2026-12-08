# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_lb_target_group" "this" {
  name        = "app"
  port        = 80
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = "vpc-a"
}

import {
  to = aws_lb_target_group.this
  id = "arn:aws:elasticloadbalancing:us-east-1::targetgroup/demo/abc"
}
EOT
}
