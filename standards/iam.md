# IAM

IAM is AWS Identity and Access Management.
An ARN is an Amazon Resource Name.
A policy value is JSON text.
JSON is JavaScript Object Notation.
These rules grade IAM roles.
Each check uses attributes that IAM discovery stores.

## SWL-IAM-001

- ID: SWL-IAM-001
- Severity: critical
- Statement: A role trust policy does not allow every principal.
- Reason: Any account can assume a role that trusts every principal.
- Source: https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles.html

### Check

- Resource type: aws_iam_role
- Attribute keys: trust_policy
- Pass: No Allow statement has a public principal.
- Fail: An Allow statement has a public principal.
- Fail: The trust_policy key is absent.
- Fail: The text is not valid JSON.
- Note: A public principal is `*`, AWS set to `*`, or a list that contains `*`.

## SWL-IAM-002

- ID: SWL-IAM-002
- Severity: critical
- Statement: A role policy does not allow every action on every resource.
- Reason: The grant gives full control of the account.
- Source: https://docs.aws.amazon.com/wellarchitected/latest/security-pillar/sec_permissions_least_privileges.html

### Check

- Resource type: aws_iam_role
- Attribute keys: out_of_scope
- Attribute keys: attached_policy_N_document
- Attribute keys: inline_policy_N_document
- Pass: No Allow statement sets Action to `*` and Resource to `*`.
- Fail: An Allow statement sets Action to `*` and Resource to `*`.
- Fail: A stored document is not valid JSON.
- Fail: The out_of_scope key is absent.
- Skip: The check does not apply when out_of_scope is true.
- Note: Action and Resource can each be one string or a list of strings.
- Note: A list fails this rule when it contains `*`.
- Note: This check reads Action and Resource. It does not read NotAction.

## SWL-IAM-003

- ID: SWL-IAM-003
- Severity: critical
- Statement: A role does not use the AdministratorAccess policy.
- Reason: The policy gives full control of the account.
- Source: https://docs.aws.amazon.com/IAM/latest/UserGuide/best-practices.html

### Check

- Resource type: aws_iam_role
- Attribute keys: out_of_scope
- Attribute keys: attached_policy_N_arn
- Pass: No policy ARN contains :iam::aws:policy/AdministratorAccess.
- Fail: A policy ARN contains :iam::aws:policy/AdministratorAccess.
- Fail: The out_of_scope key is absent.
- Skip: The check does not apply when out_of_scope is true.

## SWL-IAM-004

- ID: SWL-IAM-004
- Severity: high
- Statement: A trust for another account root has a condition.
- Reason: An open root trust lets the other account use the role at any time.
- Source: https://docs.aws.amazon.com/IAM/latest/UserGuide/confused-deputy.html

### Check

- Resource type: aws_iam_role
- Resource field: account
- Attribute keys: trust_policy
- Pass: Each Allow trust of another account root has a condition with at least one key.
- Fail: An Allow trust of another account root has no condition.
- Fail: The condition object is empty.
- Fail: The trust_policy key is absent.
- Fail: The text is not valid JSON.
- Skip: A trust of the same account does not fail this rule.
- Skip: A trust of a role ARN does not fail this rule.
- Note: An account root ARN ends in :root.
- Note: The account in that ARN is not the resource account.

## SWL-IAM-005

- ID: SWL-IAM-005
- Severity: medium
- Statement: A trust policy allows only assume-role actions.
- Reason: A trust policy only grants permission to assume the role.
- Source: https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles.html

### Check

- Resource type: aws_iam_role
- Attribute keys: trust_policy
- Pass: Each Allow Action is one assume-role action, or a list of only those actions.
- Fail: An Action is `*`, `sts:*`, or any other action.
- Fail: The trust_policy key is absent.
- Fail: The text is not valid JSON.
- Note: The actions are sts:AssumeRole and sts:AssumeRoleWithSAML.
- Note: The actions also include sts:AssumeRoleWithWebIdentity and sts:TagSession.
- Note: The actions also include sts:SetSourceIdentity.
