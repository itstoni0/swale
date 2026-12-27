# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_internet_gateway" "internet_gateway-igw-a" {
  vpc_id = "vpc-a"
}

import {
  to = aws_internet_gateway.internet_gateway-igw-a
  id = "igw-a"
}
