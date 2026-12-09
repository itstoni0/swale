# Read-only IAM policy

This document gives the IAM policy for discovery.
Discovery reads resources in one AWS account and one Region.
The policy allows only read actions.

Attach the policy to the IAM principal that runs discovery.
The policy does not grant a write action.

The services are EC2, ELB, RDS, ECS, S3, and IAM.
The IAM prefix for ELB is `elasticloadbalancing`.
The action `sts:GetCallerIdentity` records the account ID.

Many `Describe` actions do not support a resource ARN.
The policy sets `Resource` to `*`.

The policy does not allow `s3:GetObject`.
Discovery does not read S3 object bytes.
HeadBucket reads the bucket Region.
The IAM action for HeadBucket is `s3:ListBucket`.
The action `s3:List*` allows `s3:ListBucket`.
The policy does not add an action for HeadBucket.
HeadObject is not a discovery call.
The IAM action for HeadObject is `s3:GetObject`.

The S3 Control call GetPublicAccessBlock reads the account public access block.
The IAM action for that call is `s3:GetAccountPublicAccessBlock`.
GetBucketVersioning reads the version status and the MFA delete status.
The action `s3:GetBucket*` allows `s3:GetBucketVersioning`.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "DiscoveryRead",
      "Effect": "Allow",
      "Action": [
        "ec2:Describe*",
        "elasticloadbalancing:Describe*",
        "rds:Describe*",
        "ecs:Describe*",
        "ecs:List*",
        "iam:Get*",
        "iam:List*",
        "s3:List*",
        "s3:GetBucket*",
        "s3:GetEncryptionConfiguration",
        "s3:GetLifecycleConfiguration",
        "s3:GetAccelerateConfiguration",
        "s3:GetReplicationConfiguration",
        "s3:GetAccountPublicAccessBlock",
        "sts:GetCallerIdentity"
      ],
      "Resource": "*"
    }
  ]
}
```
