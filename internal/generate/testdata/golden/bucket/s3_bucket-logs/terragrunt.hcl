# Generated unit.
# This unit imports an existing resource.
# The unit also imports the resources that the module creates for it.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-s3-bucket.git?ref=v5.18.0"
}

inputs = {
  attach_policy                    = true
  attach_public_policy             = true
  block_public_acls                = true
  block_public_policy              = true
  bucket                           = "logs"
  ignore_public_acls               = false
  policy                           = "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":\"*\",\"Action\":\"s3:GetObject\",\"Resource\":\"arn:aws:s3:::logs/*\"}]}"
  region                           = "us-east-1"
  restrict_public_buckets          = true
  skip_destroy_public_access_block = false
  tags                             = { Name = "logs" }
  versioning                       = { mfa_delete = "Disabled", status = "Enabled" }
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_s3_bucket.this[0]
  id = "logs"
}

import {
  to = aws_s3_bucket_versioning.this[0]
  id = "logs"
}

import {
  to = aws_s3_bucket_public_access_block.this[0]
  id = "logs"
}

import {
  to = aws_s3_bucket_policy.this[0]
  id = "logs"
}
EOT
}
