# This file imports an existing resource.

module "db_instance-demo" {
  source                              = "git::https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_instance?ref=v7.2.2"
  allocated_storage                   = 20
  auto_minor_version_upgrade          = false
  copy_tags_to_snapshot               = false
  engine                              = "postgres"
  iam_database_authentication_enabled = true
  identifier                          = "demo"
  instance_class                      = "db.t3.micro"
  manage_master_user_password         = false
  region                              = "us-east-1"
  skip_final_snapshot                 = true
  username                            = "demo"
}

import {
  to = module.db_instance-demo.aws_db_instance.this[0]
  id = "demo"
}
