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

Swale runs only these commands in its private copy of the repository:

- `terragrunt find --json`
- `terragrunt show -json` and `terraform show -json`
- `terragrunt state pull` and `terraform state pull`

For the [remote state of a plain Terraform root](#remote-state-of-a-plain-terraform-root), Swale also runs `terraform workspace list` and one fixed form of `terraform init`.
Swale refuses every other command.
Only the commands that read state get the state profile.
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
The read of a local state thus needs no `terraform init`.

A directory is a plain Terraform root when one of these is true:

- It holds a file with the name `terraform.tfstate`.
  This includes each `terraform.tfstate.d/WORKSPACE` directory.
- It has a `backend` block with settings, or a `cloud` block.
- The repository has no Terragrunt unit, and the directory has a `backend` block or a `provider` block.
- The repository has no Terragrunt unit, and the directory is the `-repo` path and has Terraform code.

Swale reads the file at the `path` of a `local` backend, or else `terraform.tfstate`.
The file must be in the `-repo` path.

When Swale cannot read the state of a root, the scan fails, writes nothing, and names the root.
This occurs for a remote state without its setting, for a root with no state, and for a file that is not a state of version 4.
It also occurs for a directory with more than one `backend` block or `cloud` block.
To scan without that root, give a `-repo` path that does not hold it.

In a repository with a Terragrunt unit, a directory with an empty `backend` block or with only a `provider` block looks the same as a module.
Swale does not report such a directory.
When it is a root and its state is not in the repository, Swale marks its resources as unmanaged.
Terragrunt must be on the PATH also when the repository holds only plain Terraform roots.

## Remote state of a plain Terraform root

Swale reads the remote state of an `s3` backend or of a `cloud` block with a workspace name.
A different backend makes the scan fail, and the error names the root and the backend.
Each of the two needs its own setting.
Without the setting, Swale contacts no backend, and the error names the missing setting.

| Block | Setting | Credential |
| --- | --- | --- |
| `backend "s3"` | `-state-profile PROFILE` | The AWS profile |
| `cloud` | `-state-host HOST` | The token in the environment variable `TF_TOKEN_` and the host name |

Swale does not run Terraform with the code of the root.
Swale makes an empty temporary directory and writes a configuration with only the backend or the `cloud` block.
Swale then runs `terraform init` and `terraform state pull` in that directory, and it removes the directory after the read.
Terraform must be on the PATH.
No provider, module, or data source of the repository runs.
`terraform init` also cannot install a provider that the state names, because its plugin directory is empty.

Swale accepts only literal values.
A missing setting, a variable, a template, or a function call makes the scan fail.
Swale does not read a `-backend-config` file or a variable file.

### An s3 backend

Give the same `-state-profile` as for a Terragrunt unit.
The policy is the same as for a Terragrunt unit, but Swale makes no DynamoDB call.

Swale handles the settings of the block as follows:

- Terraform gets `bucket`, `key`, `region`, and `workspace_key_prefix`, after Swale checks each value.
- Swale ignores `acl`, `dynamodb_table`, `encrypt`, `force_path_style`, `kms_key_id`, `skip_credentials_validation`, `skip_metadata_api_check`, `skip_region_validation`, `skip_requesting_account_id`, `skip_s3_checksum`, `use_lockfile`, and `use_path_style`.
  They do not change which object Swale reads.
  Without a lock setting, Terraform cannot lock the state.
- Swale refuses each other setting.
  Examples are `access_key`, `profile`, `assume_role`, `endpoints`, and `https_proxy`.
  The repository can thus not select a credential or a different host.
  Put these settings in the state profile and remove them from the block, or scan a path without that root.

Swale reads the state of each workspace, not only of the default workspace.
Swale does not select a workspace, because Terraform writes an empty state when the selected workspace does not exist.
Swale reads the object of each workspace by its key.
The principal must have `s3:ListBucket`, also for prefixes below the `workspace_key_prefix`.
Without this permission the scan fails, because Swale could miss a workspace.

### A cloud block

Set the token in the environment, and name the host that can get it.

```sh
export TF_TOKEN_app_terraform_io="$(cat /path/to/token)"
swale discover -repo /path/to/terraform/repo -dir "$work" -state-host app.terraform.io
```

HCP Terraform has the host `app.terraform.io`, and this is also the host of a `cloud` block without a `hostname`.
For a different host, use its name in `-state-host`.
In the name of the variable, write `_` for each dot and `__` for each hyphen, as Terraform does.
Swale reads the token only from this variable and not from the file of `terraform login`.

The block must have an `organization` and a `workspaces` block with a `name`.
It can also have a `hostname`, and the `workspaces` block can have a `project`, which Swale ignores.
Swale refuses each other setting, for example `token` or `tags`.
When the block names a host that is not the host in `-state-host`, the scan fails before Terraform runs.
The token thus goes only to the host that you name, and to the download address that this host gives for the state.

Terraform creates a workspace that does not exist, also for `terraform state pull`.
To prevent this, Terraform calls the API through a gateway in the Swale process.
The gateway listens on a loopback port only during the read, and it passes only GET calls to the host.
When the workspace does not exist, the scan fails and no workspace is created.
Terraform gets the address of the gateway in a CLI configuration file that Swale writes, so it does not read your CLI configuration.

A token of a user or of a pipeline can usually write state.
Use a team token with only read access to the workspaces and their state when your plan permits it.
The discovery credentials do not go to Terraform, and Swale stores no token.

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
The sample repository also has a plain Terraform root with two workspaces in the same backend.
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

The `remote-state` CI job runs Terraform 1.13.5 against a false HCP Terraform and a false S3 on a loopback address.
The job makes sure that Terraform makes only GET and HEAD calls.
No CI job uses a real HCP Terraform workspace.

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

The `StateDigestRead` statement is only for Terragrunt units.
The policy does not allow `s3:PutObject`, `s3:DeleteObject`, `dynamodb:PutItem`, `dynamodb:DeleteItem`, `s3:CreateBucket`, or `dynamodb:CreateTable`.

When the state bucket uses SSE-KMS with a customer managed key, the principal also needs `kms:Decrypt` on that key.
To read fewer objects, replace `STATE_BUCKET/*` with the state key prefixes of your units.
