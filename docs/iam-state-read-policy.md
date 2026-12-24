# State-read IAM policy

This document gives the IAM policy for the state read.
Swale reads the Terraform state of each unit to mark a resource as managed.
A unit with an S3 backend keeps its state in an S3 bucket.

The state read uses a separate AWS profile.
Do not use the discovery principal for the state read.
The [discovery policy](iam-read-only-policy.md) does not allow `s3:GetObject`, and it must not.
Attach this policy to a different IAM principal, for example a role that only reads state.

## How Swale uses the profile

Give the profile name with `-state-profile` on `swale discover`, `swale watch`, or `swale mcp`.

```sh
swale discover -repo /path/to/terragrunt/repo -dir "$work" -state-profile swale-state
```

Swale runs only these commands in the repository:

- `terragrunt find --json`
- `terragrunt show -json` and `terraform show -json`
- `terragrunt state pull` and `terraform state pull`

Swale refuses every other command.
Only `show -json` and `state pull` get the state profile.
`terragrunt find --json` gets no AWS credentials.

The command environment holds `AWS_PROFILE` with the profile name.
It also holds `AWS_CONFIG_FILE` and `AWS_SHARED_CREDENTIALS_FILE` when the Swale process sets them.
Otherwise the AWS default files under the home directory apply.
The environment never holds the discovery credentials, for example `AWS_ACCESS_KEY_ID`, `AWS_SESSION_TOKEN`, or the discovery `AWS_PROFILE`.
Swale does not copy other AWS variables, such as `AWS_REGION` or `AWS_ENDPOINT_URL`.
Put each setting that the state read needs in the profile, for example `role_arn` and `source_profile`.
The instance metadata service is off for these commands.

Swale stores no profile and no credential.

## When you give no state profile

Without `-state-profile`, Swale gives Terragrunt no AWS credentials.
A unit with local state still works.
A unit with an S3 backend fails.
The scan then fails and writes nothing to the inventory store.
The error names each unit that Swale could not read, and it tells that remote state was not read.

## Plain Terraform roots

The repository can also hold Terraform roots that do not use Terragrunt.
Swale reads the local state file of such a root as a file, and it runs no Terraform command there.
The state read thus needs no `terraform init`.

A directory is a plain Terraform root when one of these is true:

- It holds a file with the name `terraform.tfstate`.
  This includes each `terraform.tfstate.d/WORKSPACE` directory.
- It has a `backend` block with settings, or a `cloud` block.
- The repository has no Terragrunt unit, and the directory has a `backend` block or a `provider` block.
- The repository has no Terragrunt unit, and the directory is the `-repo` path and has Terraform code.

Swale reads the file at the `path` of a `local` backend, or else `terraform.tfstate`.
The file must be in the `-repo` path.

Swale does not read the remote state of a plain Terraform root, also with a state profile.
When Swale cannot read the state of a root, the scan fails, writes nothing, and names the root.
This occurs for a remote backend, for a root with no state file, and for a file that is not a state of version 4.
To scan without that root, give a `-repo` path that does not hold it.

In a repository with a Terragrunt unit, a directory with an empty `backend` block or with only a `provider` block looks the same as a module.
Swale does not report such a directory.
When it is a root and its state is not in the repository, Swale marks its resources as unmanaged.
Terragrunt must be on the PATH also when the repository holds only plain Terraform roots.

## No backend bootstrap, no lock, no state write

Swale makes these settings for each command:

- `TG_BACKEND_BOOTSTRAP=false`, so that Terragrunt does not create a state bucket or a lock table.
  Terragrunt 1.2.4 does not bootstrap a backend by default.
  The setting makes sure that a different default does not change this.
- `TF_CLI_ARGS_init=-lock=false`, so that the automatic `terraform init` takes no state lock.
- `TF_INPUT=0`, so that `terraform init` cannot ask to migrate state.
  A changed backend configuration makes `init` fail.

`show -json` and `state pull` take no lock and write no state.
The policy below grants no write action.
IAM thus refuses a write also if a future Terraform or Terragrunt release tries one.

The `roundtrip` CI job checks this with Terraform 1.13.5 and Terragrunt 1.2.4 against AWS Emulator.
The job removes the local Terraform data of each S3 backend unit before the scan.
The scan thus also runs the automatic `terraform init`, as in a new clone.
After the scan, the job compares the state objects, the lock table items, and the bucket list with the values before the scan.
They must not change, and no `.tflock` object can exist.

## The repository stays unchanged

The automatic `terraform init` writes local files.
Terragrunt writes a `.terragrunt-cache` directory into the unit directory.
After the init, Terragrunt 1.2.4 also copies the `.terraform.lock.hcl` file back into the unit directory.
Only the `copy_terraform_lock_file` attribute in the unit configuration stops that copy.
No flag or environment variable stops it.

Thus Swale runs the commands in a private copy of the repository.
Swale copies the git working tree that holds the `-repo` path, so that a unit can include a file above that path.
When no directory at or above the `-repo` path holds a `.git` entry, Swale copies only the `-repo` path.
The copy does not hold `.git`, `.terragrunt-cache`, or `.terraform` directories.
The copy has an empty git repository at the top, so that `get_repo_root()` finds the top of the copy.
Swale makes the copy in the directory that `TMPDIR` names, and only the user can read it.
The units of one scan share a provider plugin cache in the same temporary directory.
Swale removes the copy and the plugin cache after the scan, also when the scan fails.

The automatic `init` thus writes into the copy.
The repository files, its lock files, and its `git status` do not change.

Swale reads local state from the copy.
Keep local state at a path in the repository, not in `.terragrunt-cache`.
Terragrunt can remove `.terragrunt-cache` at any time, and Swale does not copy it.
When a unit has its local state only in `.terragrunt-cache`, the scan fails and names the unit.

The `roundtrip` CI job makes the sample repository a git repository.
One S3 backend unit has a lock file, and the other S3 backend unit has no lock file.
After each scan, `git status --porcelain --untracked-files=all --ignored` in the sample repository must be empty.
The lock file must stay byte for byte the same, and `TMPDIR` must be empty.

## AWS calls

With Terraform 1.13.5 and Terragrunt 1.2.4, a state read makes only these AWS calls:

| Call | IAM action | When |
| --- | --- | --- |
| S3 ListObjectsV2 | `s3:ListBucket` | Always. Terraform lists the workspaces. |
| S3 HeadObject | `s3:GetObject` | Always. |
| S3 GetObject | `s3:GetObject` | Always. |
| DynamoDB GetItem | `dynamodb:GetItem` | Only when the backend has `dynamodb_table`. Terraform reads the state digest. |

A backend with `use_lockfile = true` makes no lock call for a read.

## Policy

Replace `STATE_BUCKET` with the state bucket name.
When the backends use `dynamodb_table`, replace `REGION`, `ACCOUNT_ID`, and `LOCK_TABLE`.
Otherwise remove the `StateDigestRead` statement.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "StateList",
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::STATE_BUCKET"
    },
    {
      "Sid": "StateRead",
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::STATE_BUCKET/*"
    },
    {
      "Sid": "StateDigestRead",
      "Effect": "Allow",
      "Action": "dynamodb:GetItem",
      "Resource": "arn:aws:dynamodb:REGION:ACCOUNT_ID:table/LOCK_TABLE"
    }
  ]
}
```

The policy does not allow `s3:PutObject`, `s3:DeleteObject`, `dynamodb:PutItem`, `dynamodb:DeleteItem`, `s3:CreateBucket`, or `dynamodb:CreateTable`.

When the state bucket uses SSE-KMS with a customer managed key, the principal also needs `kms:Decrypt` on that key.
To read fewer objects, replace `STATE_BUCKET/*` with the state key prefixes of your units.
