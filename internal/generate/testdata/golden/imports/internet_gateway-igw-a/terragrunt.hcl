# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_internet_gateway" "this" {
  vpc_id = "vpc-a"
}

import {
  to = aws_internet_gateway.this
  id = "igw-a"
}
EOT
}
