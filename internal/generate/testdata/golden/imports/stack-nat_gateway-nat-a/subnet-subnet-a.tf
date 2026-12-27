# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_subnet" "subnet-subnet-a" {
  cidr_block = "10.0.1.0/24"
  vpc_id     = "vpc-a"
}

import {
  to = aws_subnet.subnet-subnet-a
  id = "subnet-a"
}
