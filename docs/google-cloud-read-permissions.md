# Google Cloud read permissions

This document gives the permissions for the discovery of one Google Cloud project.
Swale reads the project and its enabled services.
Swale makes no write call.

```sh
swale discover -provider gcp -project sample-project -repo /path/to/terragrunt/repo -dir "$work"
```

Give the project ID, not the project number.
`swale watch` and `swale mcp` accept the same two flags.
One store can hold an AWS account and more than one project.

## Permissions

| Call | Permission |
| --- | --- |
| `GET https://cloudresourcemanager.googleapis.com/v3/projects/PROJECT_ID` | `resourcemanager.projects.get` |
| `GET https://serviceusage.googleapis.com/v1/projects/PROJECT_ID/services` | `serviceusage.services.list` |

These calls are the complete list.
Swale refuses each other host, method, path, and query parameter before the call leaves the process.
Swale refuses a call for a different project.
Swale does not follow a redirect.

Grant the two permissions on the project with a custom role.

```yaml
title: Swale discovery
stage: GA
includedPermissions:
  - resourcemanager.projects.get
  - serviceusage.services.list
```

The Cloud Resource Manager API and the Service Usage API must be enabled.
When an API is not enabled, the scan names the source `project` as failed and records no removal.

## Credentials

Swale uses the first credential that it finds:

1. The access token in the environment variable `GOOGLE_OAUTH_ACCESS_TOKEN`.
2. Application Default Credentials.

Swale asks for the scope `https://www.googleapis.com/auth/cloud-platform.read-only`.
A token from the environment and a user credential keep their own scopes.
Thus the custom role is the limit that you must set.

Application Default Credentials can call a token server to get an access token.
That call goes through the Google authentication library and not through the list above.
Each API call goes through the list.

No output, error, or store file holds the token.
A failed call gives only the HTTP status and the code words of the API, such as `PERMISSION_DENIED`.

A user credential needs a quota project.
Swale reads it from `GOOGLE_CLOUD_QUOTA_PROJECT`, or from the credential file.
The principal then also needs `serviceusage.services.use` on the quota project.

## Scope of a scan

The scope of a scan is the project.
Swale records a removal only for a resource of the scanned project, and only after each call of its source succeeds.
When someone disables a service, the next scan records a removal of that service.
When the project does not exist or the principal has no access, the scan fails and records no removal.

## State read

Swale marks a resource as managed when the Terraform state of a unit holds its type and its ID.
Swale does not give `GOOGLE_OAUTH_ACCESS_TOKEN` or `GOOGLE_APPLICATION_CREDENTIALS` to Terragrunt.
Terragrunt can still find the credential file of the gcloud CLI under the home directory.
A unit with a `gcs` backend can use only that file.
When Swale cannot read the state of a unit, the scan fails, writes nothing, and names the unit.

## Reports and generated units

The standards have no rule for Google Cloud, so `swale report` gives no finding for these resources.
The catalog has no entry for Google Cloud.
When the store holds an unmanaged Google Cloud resource, `swale generate` writes the AWS units, names each type without an entry, and exits with status 1.
