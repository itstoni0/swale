# RDS

RDS is Amazon Relational Database Service.
These rules grade RDS databases.
Each check uses attributes that RDS discovery stores.

## SWL-RDS-001

- ID: SWL-RDS-001
- Severity: critical
- Statement: RDS storage is encrypted.
- Reason: Encryption protects the stored database.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Overview.Encryption.html
- Benchmark: CIS AWS Foundations Benchmark v5.0.0, control 2.2.1, https://www.cisecurity.org/benchmark/amazon_web_services

### Check

- Resource type: aws_db_instance
- Attribute keys: storage_encrypted
- Pass: The value is true.
- Fail: The value is false.
- Fail: The key is absent.

## SWL-RDS-002

- ID: SWL-RDS-002
- Severity: critical
- Statement: An RDS database is not publicly accessible.
- Reason: A public database accepts connections from the internet.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_VPC.WorkingWithRDSInstanceinaVPC.html
- Benchmark: CIS AWS Foundations Benchmark v5.0.0, control 2.2.3, https://www.cisecurity.org/benchmark/amazon_web_services

### Check

- Resource type: aws_db_instance
- Attribute keys: publicly_accessible
- Pass: The value is false.
- Fail: The value is true.
- Fail: The key is absent.

## SWL-RDS-003

- ID: SWL-RDS-003
- Severity: high
- Statement: An RDS database keeps backups for at least seven days.
- Reason: Seven days of backups give time to restore a bad change.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_WorkingWithAutomatedBackups.html

### Check

- Resource type: aws_db_instance
- Attribute keys: backup_retention_period
- Pass: The integer value is 7 or more.
- Fail: The integer is less than 7.
- Fail: The value is not an integer.
- Fail: The key is absent.

## SWL-RDS-004

- ID: SWL-RDS-004
- Severity: high
- Statement: Deletion protection is on for an RDS database.
- Reason: The guard blocks deletion of the database.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_DeleteInstance.html

### Check

- Resource type: aws_db_instance
- Attribute keys: deletion_protection
- Pass: The value is true.
- Fail: The value is false.
- Fail: The key is absent.

## SWL-RDS-005

- ID: SWL-RDS-005
- Severity: medium
- Statement: An RDS database runs in at least two Availability Zones.
- Reason: One Availability Zone is a single place of failure.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Concepts.MultiAZ.html
- Benchmark: CIS AWS Foundations Benchmark v5.0.0, control 2.2.4, https://www.cisecurity.org/benchmark/amazon_web_services

### Check

- Resource type: aws_db_instance
- Attribute keys: multi_az
- Pass: The value is true.
- Fail: The value is false.
- Fail: The key is absent.
