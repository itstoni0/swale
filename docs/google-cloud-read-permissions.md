# Google Cloud read permissions

This document gives the permissions for the discovery of one Google Cloud project.
Swale reads the project, its enabled services, its Firebase apps, its API keys, its service accounts, its custom roles, and the members of its IAM policy.
Swale makes no write call.

```sh
swale discover -provider gcp -project sample-project -repo /path/to/terragrunt/repo -dir "$work"
```

Give the project ID, not the project number.
`swale watch` and `swale mcp` accept the same two flags.
One store can hold an AWS account and more than one project.

## Permissions

Each source has its own permissions.

| Source | Call | Permission |
| --- | --- | --- |
| `project` | `GET https://cloudresourcemanager.googleapis.com/v3/projects/PROJECT_ID` | `resourcemanager.projects.get` |
| `project` | `GET https://serviceusage.googleapis.com/v1/projects/PROJECT_ID/services` | `serviceusage.services.list` |
| `firebase` | `GET https://firebase.googleapis.com/v1beta1/projects/PROJECT_ID` | `firebase.projects.get` |
| `firebase` | `GET https://firebase.googleapis.com/v1beta1/projects/PROJECT_ID/androidApps` | `firebase.clients.list` |
| `firebase` | `GET https://firebase.googleapis.com/v1beta1/projects/PROJECT_ID/iosApps` | `firebase.clients.list` |
| `firebase` and `api-keys` | `GET https://apikeys.googleapis.com/v2/projects/PROJECT_ID/locations/global/keys` | `apikeys.keys.list` |
| `service-accounts` | `GET https://iam.googleapis.com/v1/projects/PROJECT_ID/serviceAccounts` | `iam.serviceAccounts.list` |
| `service-accounts` | `GET https://iam.googleapis.com/v1/projects/PROJECT_ID/serviceAccounts/EMAIL/keys` | `iam.serviceAccountKeys.list` |
| `custom-roles` | `GET https://iam.googleapis.com/v1/projects/PROJECT_ID/roles` | `iam.roles.list` |
| `project-iam` | `POST https://cloudresourcemanager.googleapis.com/v3/projects/PROJECT_ID:getIamPolicy` | `resourcemanager.projects.getIamPolicy` |

These calls are the complete list.
`getIamPolicy` uses POST, and it only reads.
Swale refuses each other host, method, path, and query parameter before the call leaves the process.
Swale refuses a call for a different project.
Swale does not follow a redirect.

Grant the permissions on the project with a custom role.

```yaml
title: Swale discovery
stage: GA
includedPermissions:
  - apikeys.keys.list
  - firebase.clients.list
  - firebase.projects.get
  - iam.roles.list
  - iam.serviceAccountKeys.list
  - iam.serviceAccounts.list
  - resourcemanager.projects.get
  - resourcemanager.projects.getIamPolicy
  - serviceusage.services.list
```

Do not grant `apikeys.keys.getKeyString`.
Swale does not use it.

## A disabled API or a missing permission

These APIs must be enabled for a complete scan:

- Cloud Resource Manager API
- Service Usage API
- Firebase Management API
- API Keys API
- Identity and Access Management (IAM) API

When an API is not enabled or a permission is missing, the scan names each source that needs it in `failed`.
Swale then records no removal and no change for the resource types of that source.
The other sources still write their resources.
The command exits with status 1, and the scan is not complete.
Thus a scan of a project without Firebase is never complete, and rule `SWL-CHK-009` of `swale check` does not pass for its inventory.

The source `firebase` reads the API keys only to link an app to its key.
When the API Keys API refuses that call, the source `firebase` still completes.
The app then has no link to its key, and the attribute `api_key_id` keeps the UID of the key.
When that call fails for a different reason, the source `firebase` fails.

## Credentials

Swale uses the first credential that it finds:

1. The access token in the environment variable `GOOGLE_OAUTH_ACCESS_TOKEN`.
2. Application Default Credentials.

Swale asks for two access tokens:

| Scope | Used for |
| --- | --- |
| `https://www.googleapis.com/auth/cloud-platform.read-only` | Each API other than IAM. |
| `https://www.googleapis.com/auth/iam` | Only calls to `iam.googleapis.com`. |

The IAM API has no read-only scope.
The Google references for [service accounts](https://cloud.google.com/iam/docs/reference/rest/v1/projects.serviceAccounts/list), [keys](https://cloud.google.com/iam/docs/reference/rest/v1/projects.serviceAccounts.keys/list), and [roles](https://cloud.google.com/iam/docs/reference/rest/v1/projects.roles/list) name only the scopes `iam` and `cloud-platform`.
Swale uses `iam`, because `cloud-platform` gives access to each API.
The `iam` scope also permits a write.
The list of calls above and the custom role thus stay the guard against a write.

A token from the environment goes to each API and keeps its own scopes.
It must have the scope `cloud-platform`, or the scopes `iam` and `cloud-platform.read-only`.
A user credential also keeps its own scopes.
Thus the custom role is the limit that you must set.

Some APIs, for example the Firebase Management API, refuse a user credential that has no quota project.
The answer then has the reason `SERVICE_DISABLED`, also when the API is enabled in the project.
Swale reads the quota project from the environment variable `GOOGLE_CLOUD_QUOTA_PROJECT`, or from the file of the Application Default Credentials.
Set the variable to the ID of the project that you scan.
The principal must also have the permission `serviceusage.services.use` on the quota project.

Application Default Credentials can call a token server to get an access token.
That call goes through the Google authentication library and not through the list above.
Each API call goes through the list.

No output, error, or store file holds the token.
A failed call gives only the HTTP status and the code words of the API, such as `PERMISSION_DENIED`.

## Data in the store

Swale does not read the value of an API key, and it ignores a value that an answer holds.
Swale does not read the private key data or the public key data of a service account key.
The store holds the ID, the dates, and the status of each key.

The store holds the email addresses of people.
A member of the IAM policy can be a person, for example `user:ada@example.com`.
The address is in the resource ID and in the attribute `member`, because the inventory must show who has which role.
The scan log and the summary of a scan also hold these IDs.
Keep the output directory private.

## Resources

| Type | Links |
| --- | --- |
| `google_firebase_project` | The project. |
| `google_firebase_android_app`, `google_firebase_apple_app` | The project and the API key. |
| `google_apikeys_key` | The project. A key that is bound to a service account of the project also links to that account. |
| `google_service_account` | The project. |
| `google_service_account_key` | The project and the service account. |
| `google_project_iam_custom_role` | The project. |
| `google_project_iam_member` | The project. |

Swale does not read web apps, deleted resources, or system-managed service account keys.
Swale does not read the IAM policy of a folder, of an organization, or of one resource.
A principal can thus have more access than the inventory shows.

## Scope of a scan

The scope of a scan is the project.
Swale records a removal only for a resource of the scanned project, and only after each call of its source succeeds.
When someone disables a service, the next scan records a removal of that service.
When the project does not exist or the principal has no access, the scan fails and records no removal.

## State read

Swale marks a resource as managed when the Terraform state of a unit or of a plain Terraform root holds its type and its ID.
A member of the IAM policy is also managed when the state holds a `google_project_iam_binding` or a `google_project_iam_policy` that grants the role to that member.
Refer to [Plain Terraform roots](iam-state-read-policy.md#plain-terraform-roots).
Swale does not give `GOOGLE_OAUTH_ACCESS_TOKEN` or `GOOGLE_APPLICATION_CREDENTIALS` to Terragrunt.
Terragrunt can still find the credential file of the gcloud CLI under the home directory.
A unit with a `gcs` backend can use only that file.
Swale does not read a `gcs` backend of a plain Terraform root.
For an `s3` backend or a `cloud` block, refer to [Remote state of a plain Terraform root](iam-state-read-policy.md#remote-state-of-a-plain-terraform-root).
When Swale cannot read the state of a unit or of a root, the scan fails, writes nothing, and names it.

## Reports and generated units

`swale report` grades the API keys, the service account keys, and the members of the IAM policy.
Refer to the [Google Cloud rules](../standards/gcp.md).
The standards have no rule for the other types.

A rule does not pass when Swale could not read its data.
The report then holds a finding with `"result": "not-read"`, and the resource of the finding is the project or the resource without a usable value.
A finding without the field `result` tells that the resource breaks the rule.
The scan log records which types the last scan of the project read.
A scan log from an earlier release does not record them, so each rule gives a not-read finding until the next scan.
When a scan does not read a type, the report also grades the resources of that type from the earlier scan.

The catalog has no entry for Google Cloud.
When the store holds an unmanaged Google Cloud resource, `swale generate` writes the AWS units, names each type without an entry, and exits with status 1.
