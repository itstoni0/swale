# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_nat_gateway" "nat_gateway-nat-a" {
  allocation_id     = "eipalloc-a"
  connectivity_type = "public"
  subnet_id         = "subnet-a"
}

import {
  to = aws_nat_gateway.nat_gateway-nat-a
  id = "nat-a"
}
