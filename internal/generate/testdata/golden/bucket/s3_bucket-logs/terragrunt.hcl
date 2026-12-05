# Generated unit.
# This unit imports an existing resource.

terraform {
  source = "git::https://github.com/terraform-aws-modules/terraform-aws-s3-bucket.git?ref=v5.18.0"
}

inputs = {
  block_public_acls       = true
  block_public_policy     = true
  bucket                  = "logs"
  ignore_public_acls      = false
  policy                  = "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":\"*\",\"Action\":\"s3:GetObject\",\"Resource\":\"arn:aws:s3:::logs/*\"}]}"
  region                  = "us-east-1"
  restrict_public_buckets = true
  tags                    = { Name = "logs" }
  versioning              = { status = "Enabled" }
}

generate "imports" {
  path      = "imports.tf"
  if_exists = "overwrite_terragrunt"
  contents  = <<-EOT
import {
  to = aws_s3_bucket.this[0]
  id = "logs"
}
EOT
}
