# Swale recommendations

- SWL-RDS-001 (critical) "aws_db_instance/a". Expected: RDS storage is encrypted.
- SWL-RDS-002 (critical) "aws_db_instance/a". Expected: An RDS database is not publicly accessible.
- SWL-RDS-001 (critical) "aws_db_instance/b". Expected: RDS storage is encrypted.
- SWL-RDS-002 (critical) "aws_db_instance/b". Expected: An RDS database is not publicly accessible.
- SWL-RDS-003 (high) "aws_db_instance/a". Expected: An RDS database keeps backups for at least seven days.
- SWL-RDS-004 (high) "aws_db_instance/a". Expected: Deletion protection is on for an RDS database.
- SWL-RDS-003 (high) "aws_db_instance/b". Expected: An RDS database keeps backups for at least seven days.
- SWL-RDS-004 (high) "aws_db_instance/b". Expected: Deletion protection is on for an RDS database.
- SWL-RDS-005 (medium) "aws_db_instance/a". Expected: An RDS database runs in at least two Availability Zones.
- SWL-RDS-005 (medium) "aws_db_instance/b". Expected: An RDS database runs in at least two Availability Zones.
