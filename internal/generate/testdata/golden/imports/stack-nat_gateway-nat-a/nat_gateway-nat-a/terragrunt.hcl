# Generated unit.
# The catalog has no module for this type.
# This unit imports the resource at the provider address.

generate "resource" {
  path      = "main.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
resource "aws_nat_gateway" "this" {
  allocation_id     = "eipalloc-a"
  connectivity_type = "public"
  subnet_id         = "subnet-a"
}

import {
  to = aws_nat_gateway.this
  id = "nat-a"
}
EOT
}
