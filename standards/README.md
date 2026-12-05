# Swale architecture standards

These files are the standards that Swale grades resources against.
One file holds the rules for one area.
The Go package `internal/standards` lists the same rule IDs.
This package does not grade a resource.

## Rule ID

A rule ID has the form SWL-AREA-NNN.
SWL means Swale.
AREA is the area code.
NNN is three digits.
The numbers start at 001.
The numbers stay in order in that area.

The area codes follow.

- NET is the network area.
- S3 is the S3 area.
- IAM is the IAM area.
- ECS is the ECS area.
- ALB is the load balancer area.
- RDS is the RDS area.

An example ID is SWL-S3-001.

## Severity

- critical: A critical finding exposes data to the public or gives control of the account. Fix a critical finding first.
- high: A high finding weakens protection or recovery. Fix a high finding in the current work.
- medium: A medium finding makes a later outage more likely. Plan the fix.
- low: A low finding is a small deviation from the standard. Fix it in a later change.

This version has no low rule.
The low value is ready for a later rule.

## File format

Each rule has an ID, a severity, a statement, a reason, and a source link.
The check section names the inventory resource type.
The check section names the attribute keys.
Every Pass line is required when the check applies.
Any Fail line fails the check.
A Skip line means the check does not apply.
The letter N in an attribute key stands for a positive integer.
The series starts at 1.
The series ends when the next key is absent.
A link line names the relation and the target type.
The relation is member_of or uses.

## Files

- `network.md` holds the network rules.
- `s3.md` holds the S3 rules.
- `iam.md` holds the IAM rules.
- `ecs.md` holds the ECS rules.
- `alb.md` holds the load balancer rules.
- `rds.md` holds the RDS rules.

## Approval

Tone approves each new rule in the pull request that adds the rule.
A change to a rule uses the same approval.

## Scope

The areas are network, S3, IAM, ECS, ALB, and RDS.
The rules are architecture practice.
A rule uses only values that discovery stores today.
