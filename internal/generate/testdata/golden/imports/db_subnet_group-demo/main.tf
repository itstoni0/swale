# This file imports an existing resource.
# The catalog has no module that fits this type.

resource "aws_db_subnet_group" "db_subnet_group-demo" {
  description = "database subnets"
  name        = "demo"
  subnet_ids  = ["subnet-extra"]
}

import {
  to = aws_db_subnet_group.db_subnet_group-demo
  id = "demo"
}
