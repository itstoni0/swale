# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_route_table" "route_table-rtb-a" {
  vpc_id = "vpc-a"
}

import {
  to = aws_route_table.route_table-rtb-a
  id = "rtb-a"
}
