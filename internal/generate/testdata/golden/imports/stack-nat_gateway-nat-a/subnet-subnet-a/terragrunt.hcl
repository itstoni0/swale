# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_subnet" "this" {
  cidr_block = "10.0.1.0/24"
  vpc_id     = "vpc-a"
}

import {
  to = aws_subnet.this
  id = "subnet-a"
}
EOT
}
