# Google Cloud

IAM is Identity and Access Management.
API is Application Programming Interface.
These rules grade the mobile side of a Google Cloud project, which is also a Firebase project.
Each check uses attributes that Google Cloud discovery stores.
A rule does not pass when Swale could not read its data.
The report then holds a finding with the result `not-read`.
The scan log tells which types the last scan of a project read.
When that scan did not read the type of a rule, the finding names the project.
When one resource does not hold a usable value, the finding names the resource.

## SWL-GCP-001

- ID: SWL-GCP-001
- Severity: high
- Statement: An API key has an API restriction.
- Reason: A key without an API restriction can call each enabled API that accepts an API key.
- Source: https://docs.cloud.google.com/docs/authentication/api-keys
- Fix: Add an API restriction that lists only the APIs that the app calls.

### Check

- Resource type: google_apikeys_key
- Attribute keys: api_targets
- Pass: The list in api_targets has at least one API.
- Fail: The list in api_targets is empty.
- Not read: The last scan of the project did not read the API keys.
- Not read: The api_targets key is absent, or its text is not a JSON list.
- Note: An application restriction, such as an Android package name, does not replace an API restriction.
- Note: The rule also applies to a key that Firebase makes. Firebase restricts its keys by default.
- Note: Refer to https://firebase.google.com/docs/projects/api-keys for the keys that Firebase makes.
- Note: This check does not tell if the list holds an API that the app does not use.

## SWL-GCP-002

- ID: SWL-GCP-002
- Severity: medium
- Statement: A user-managed service account key is not older than 90 days.
- Reason: A leaked key gives access until a person deletes it, and rotation makes that time shorter.
- Source: https://docs.cloud.google.com/iam/docs/key-rotation
- Fix: Use an attached service account or Workload Identity Federation. If you must keep a key, make a new key and delete the old key.

### Check

- Resource type: google_service_account_key
- Attribute keys: valid_after
- Pass: The date in valid_after is not more than 90 days before the time of the report.
- Fail: The date in valid_after is more than 90 days before the time of the report.
- Not read: The last scan of the project did not read the service account keys.
- Not read: The date in valid_after is absent, is not valid, or is in the future.
- Note: Discovery does not store a key that Google manages, because Google rotates it.
- Note: A disabled key and an expired key also fail. Delete a key that nobody uses.
- Note: The start date of the certificate gives the age of an uploaded key. That date can differ from the upload date.

## SWL-GCP-003

- ID: SWL-GCP-003
- Severity: high
- Statement: A service account does not have a basic role on the project.
- Reason: A basic role gives thousands of permissions in all services to each person or workload that controls the account.
- Source: https://docs.cloud.google.com/iam/docs/roles-overview
- Fix: Give the account a predefined role or a custom role with only the necessary permissions, and then remove the basic role.

### Check

- Resource type: google_project_iam_member
- Attribute keys: role
- Attribute keys: member
- Resource type: google_project
- Attribute keys: number
- Pass: The member is not a service account, or the role is not a basic role.
- Fail: The member is a service account, and the role is a basic role.
- Skip: The member is the Google APIs Service Agent of the same project, and the role is roles/editor.
- Not read: The last scan of the project did not read the IAM policy.
- Not read: The role or the member is absent.
- Not read: The project number is absent, and the member is a Google APIs Service Agent with the role roles/editor.
- Note: The basic roles are roles/admin, roles/writer, and roles/reader.
- Note: The legacy basic roles are roles/owner, roles/editor, and roles/viewer.
- Note: The address of that agent is the project number and @cloudservices.gserviceaccount.com. Google gives it the role.
- Note: Refer to https://docs.cloud.google.com/iam/docs/service-account-types for the service agents and their roles.
- Note: A different service agent with a basic role fails. The Google reference lists no other agent with a basic role.
- Note: A person with a basic role passes. A deleted service account also passes.
- Note: The check does not read a grant on a folder or an organization, or the members of a group.

## SWL-GCP-004

- ID: SWL-GCP-004
- Severity: high
- Statement: A default service account does not have the editor role.
- Reason: Each workload that names no other account can then read and change all resources in the project.
- Source: https://docs.cloud.google.com/iam/docs/best-practices-service-accounts
- Fix: Give each workload its own service account, and then replace the editor role of the default account with less permissive roles.

### Check

- Resource type: google_project_iam_member
- Attribute keys: role
- Attribute keys: member
- Pass: The member is not a default service account, or the role is not roles/editor.
- Fail: The member is a default service account, and the role is roles/editor.
- Not read: The last scan of the project did not read the IAM policy.
- Not read: The role or the member is absent.
- Note: The Compute Engine account is the project number and -compute@developer.gserviceaccount.com.
- Note: The App Engine account is the project ID and @appspot.gserviceaccount.com.
- Note: This grant also breaks SWL-GCP-003. The two rules stay independent, so that a person can remove one of them.
