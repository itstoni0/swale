# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_route_table" "this" {
  vpc_id = "vpc-a"
}

import {
  to = aws_route_table.this
  id = "rtb-a"
}
EOT
}
