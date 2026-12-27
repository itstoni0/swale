# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_subnet" "subnet-subnet-0abc2222" {
  tags   = { Name = "app-a" }
  vpc_id = "vpc-0abc1111"
}

import {
  to = aws_subnet.subnet-subnet-0abc2222
  id = "subnet-0abc2222"
}
