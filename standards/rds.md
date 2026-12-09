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

## SWL-RDS-006

- ID: SWL-RDS-006
- Severity: medium
- Statement: Automatic minor version upgrade is on for an RDS database.
- Reason: Minor versions fix security issues and bugs in the database engine.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_UpgradeDBInstance.Maintenance.html

### Check

- Resource type: aws_db_instance
- Attribute keys: auto_minor_version_upgrade
- Pass: The value is true.
- Fail: The value is false.
- Fail: The key is absent.

## SWL-RDS-007

- ID: SWL-RDS-007
- Severity: medium
- Statement: IAM database authentication is on for an RDS database.
- Reason: IAM authentication replaces a long-lived database password with a short-lived token.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/UsingWithRDS.IAMDBAuth.html

### Check

- Resource type: aws_db_instance
- Attribute keys: engine
- Attribute keys: iam_database_authentication_enabled
- Skip: The check does not apply when engine is present and is not an engine in the note.
- Pass: The iam_database_authentication_enabled value is true.
- Fail: The value is false.
- Fail: The key is absent.
- Note: The engines are mariadb, mysql, postgres, aurora-mysql, and aurora-postgresql.
- Note: IAM authentication is available only for these engines.

## SWL-RDS-008

- ID: SWL-RDS-008
- Severity: high
- Statement: Secrets Manager manages the master user password of an RDS database.
- Reason: Secrets Manager keeps the password out of code and rotates it.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/rds-secrets-manager.html

### Check

- Resource type: aws_db_instance
- Attribute keys: engine
- Attribute keys: master_user_secret_status
- Attribute keys: read_replica_source
- Attribute keys: read_replica_source_cluster
- Skip: The check does not apply when the engine value starts with aurora.
- Skip: The check does not apply when read_replica_source is not empty.
- Skip: The check does not apply when read_replica_source_cluster is not empty.
- Pass: The value is active, creating, or rotating.
- Fail: The value is impaired.
- Fail: The key is absent.
- Note: An absent key means that RDS does not manage the password.
- Note: Aurora manages the password on the DB cluster, not on the DB instance.
- Note: A read replica takes its master user from the source database or the source DB cluster.
