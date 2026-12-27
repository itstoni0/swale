# Swale writes no backend, because it does not know where the state must be.
# Add a backend to the terraform block before the first apply.
# The provider refuses the credentials of each account that is not in allowed_account_ids.

terraform {
  required_version = ">= 1.11.1"

  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.71" }
  }
}

provider "aws" {
  region              = "us-east-1"
  allowed_account_ids = ["111122223333"]
}
