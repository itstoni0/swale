# This file imports an existing resource.

module "iam_role-app" {
  source                          = "git::https://github.com/terraform-aws-modules/terraform-aws-iam.git//modules/iam-role?ref=v6.12.0"
  name                            = "app"
  override_trust_policy_documents = ["{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":{\"Service\":\"ec2.amazonaws.com\"},\"Action\":\"sts:AssumeRole\"}]}"]
  path                            = "/"
  policies                        = { policy_1 = "arn:aws:iam::111122223333:policy/app" }
  tags                            = { Name = "app" }
  use_name_prefix                 = false
}

import {
  to = module.iam_role-app.aws_iam_role.this[0]
  id = "app"
}
