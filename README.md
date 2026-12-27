# Swale

Swale writes plain Terraform roots for your unmanaged cloud resources, using modules from whatever catalog you already use.
It reads the state of repositories that use Terragrunt or plain Terraform.

## Install and run

Install the Go version in `go.mod`, Terraform, Terragrunt, the AWS CLI, and jq.
From this checkout run `go install ./cmd/swale` and add the Go bin directory to PATH.
For AWS discovery, configure a role with the [read-only IAM policy](docs/iam-read-only-policy.md).
To read remote Terraform state, configure a separate profile with the [state-read IAM policy](docs/iam-state-read-policy.md).

For a local example, install [AWS Emulator](docs/aws-emulator.md) version 1.0.385.
Start it in a separate terminal with `aws-emulator --telemetry off --auth off`.
From the checkout, run the following commands.
The script creates two subnets, one application load balancer, one DB instance, one security group, one ECS cluster, and one ECS service in the emulator.
The load balancer, the DB instance, the security group, the cluster, and the service use values that differ from the module defaults.
The security group has ingress and egress rules that differ from the AWS defaults.
The generated code of a security group turns off exclusive rules, so an apply does not remove an existing rule.
The script also creates two S3 buckets.
One bucket has versioning with MFA delete, a public access block, and a bucket policy.
The other bucket has none of these.
The script also creates one VPC with no tags.
AWS gives this VPC a default security group, a default network ACL, and a main route table.
The script then discovers the fixtures, checks the sample repository, grades the inventory, generates Terraform roots, and runs `terraform plan` on each root.
Each plan must show only imports.
The root for the first bucket also imports the versioning, the public access block, and the bucket policy.
The ECS cluster plan can also create one `time_sleep` resource, which makes no AWS call.
The script applies one root with local state, and a new scan must mark each resource of that root as managed.
The script also adds two sample Terragrunt units that keep their state in an S3 backend in the emulator.
One unit uses the S3 lock file, and the other unit uses a DynamoDB lock table.
Each unit manages one bucket.
A scan without a state profile must fail and name both units.
A scan with a state profile must mark both buckets as managed and must not change the state bucket or the lock table.
After each scan, `git status` in the sample repository must show no change.

```sh
work=$(mktemp -d)
scripts/roundtrip.sh "$work"
cat "$work/report.md"
```

To run against your own repository, use an output directory outside the checkout.

```sh
work=$(mktemp -d)
swale discover -repo /path/to/terragrunt/repo -dir "$work"
swale report -dir "$work"
swale generate -dir "$work"
```

When the repository keeps state in an S3 backend, add `-state-profile` with the name of the state-read profile.

```sh
swale discover -repo /path/to/terragrunt/repo -dir "$work" -state-profile swale-state
```

Only `show -json` and `state pull` get this profile.
Swale never gives the discovery credentials to Terragrunt.
Without `-state-profile`, Swale reads only local state.
When Swale cannot read the state of a unit, the scan fails, writes nothing, and names each unit that it could not read.
Swale also reads the local state of a Terraform root that does not use Terragrunt.
Refer to [Plain Terraform roots](docs/iam-state-read-policy.md#plain-terraform-roots).
Swale reads the state in a private temporary copy of the repository, so that the repository stays unchanged.
Swale removes the copy after the scan.
Refer to [The repository stays unchanged](docs/iam-state-read-policy.md#the-repository-stays-unchanged).
`swale watch` and `swale mcp` also accept `-state-profile`.
Refer to the [state-read IAM policy](docs/iam-state-read-policy.md).

`swale discover` writes the resources to a versioned inventory store in the `inventory` directory of the output directory.
Each later `swale discover` appends a version only for a resource that changed.
When discovery no longer finds a resource, Swale appends a removal version and keeps the older versions.
Swale records a removal only for the account and the Region of the scan, and only for a resource type whose discovery completed without an error.
A global resource, such as an IAM role or the S3 account public access block, has no Region.
Swale keeps one document for each global resource in the account, so a scan of a different Region does not add a version.
Swale records a removal of a global resource when a complete discovery in any Region of the account does not find it.
A store from an earlier release keeps the scan Region on each IAM role.
The first scan after the upgrade adds one version that clears that Region, and the stable ID does not change.
The command prints a JSON summary of the resources that were added, changed, and removed.
`swale report` and `swale generate` read the current resources from the store.

To read a Google Cloud project with its Firebase apps, API keys, and IAM resources, refer to [Google Cloud](docs/google-cloud-read-permissions.md).

```sh
swale discover -provider gcp -project sample-project -repo /path/to/terragrunt/repo -dir "$work"
```

## Keep the inventory current

`swale watch` keeps the inventory current while it runs.

```sh
swale watch -repo /path/to/terragrunt/repo -dir "$work" -interval 15m
```

The command does one scan at startup and then one scan at each interval.
The interval is the time from the start of one scan to the start of the next scan.
When a scan takes more time than the interval, Swale skips the scans that were due during that scan.
Two scans never run at the same time.

Each scan appends one JSON line to `scan-log.jsonl` in the output directory.
`swale discover` also appends this line.
The line holds the scan time, the counts by type, and the IDs that were added, changed, and removed.
The line also holds the names of the discoverers that failed and the error text.
For a Google Cloud project, the line also holds the project and the types that the scan read.
A failed scan does not stop the command.
The command also writes each line to standard output.

An interrupt signal (Ctrl-C) or SIGTERM stops the command after the current scan writes its result.
A second signal stops the command immediately.
When Swale cannot write to the scan log, the command stops with an error.

For an MCP client, set the command to `swale` and the arguments to
`mcp -repo /path/to/terragrunt/repo -dir /path/to/private/output`.
The stdio server exposes the same discover, report, and generate operations.
It also exposes the `ledger_append`, `ledger_verify`, and `ledger_export` tools.
It also exposes the list, show, history, blame, and changes queries as tools with the same names.
It also exposes the `check` tool and the `context` tool.
Add `-refresh 15m` to the arguments, so that the server keeps the inventory current while it runs.
The refresh uses the same schedule and the same scan log as `swale watch`.
A discover tool call and a refresh scan never run at the same time.
When Swale cannot write to the scan log, the server stops with an error.

## Import the unmanaged resources

`swale generate` writes plain Terraform roots into the `units` directory of the output directory.
Each root imports unmanaged AWS resources, and it holds no Terragrunt code.
Swale never runs a plan or an apply.

- A resource without links gives one root with the name `<unit>/`.
  Its code is in `main.tf`.
- Linked resources of one account and Region give one root together with the name `stack-<unit>/`.
  Each resource has its own `.tf` file, and one plan shows the full group.
- A resource type with a module in the catalog gives a `module` block with the pinned source.
  Each other type gives a `resource` block.
- The file `providers.tf` holds the `terraform` block and the `provider` block.
  The provider has the Region and the account ID from the inventory in `region` and `allowed_account_ids`.
  A plan with the credentials of a different account thus fails.
- An IAM role is global and has no Region in the inventory.
  Its provider block has the Region of the IAM control plane, which is `us-east-1` for the standard partition.

Do these steps for each root:

1. Copy the root into your repository.
2. Add a `backend` block or a `cloud` block to the `terraform` block in `providers.tf` before the first apply.
   Swale writes no backend, because it does not know where the state must be.
3. Replace each `replace-me` value.
   Swale writes this placeholder and a comment for a secret value.
4. Run `terraform init` and `terraform plan`, and make sure that the plan shows only imports.
   The ECS cluster module also creates one `time_sleep` resource.
   Do not apply a plan that changes or replaces a live resource, and correct the code first.
   The plan of an IAM role or of a load balancer listener can show such a change, because Swale does not read each of their settings.
5. Commit `.terraform.lock.hcl` together with the root.

Refer to [Plan in a pull request](docs/pull-request-pipeline.md) for a safe path to the apply.

Swale does not replace a file.
When the directory of a root holds a file, the command fails and writes nothing.
An earlier release wrote Terragrunt units into the same directory.
Move them away, or use a new output directory, before you run this release.

## Check a plan before an apply

`swale check` tells if one Terraform plan is safe to apply.
It compares the plan with the intent file of the stack, with an optional request, and with the inventory.
It writes one JSON verdict and exits with status 1 when the plan is not safe or when Swale does not understand it.

```sh
terraform show -json plan.tfplan > plan.json
swale check -plan plan.json -intent swale.json -request request.json -dir "$work"
```

Refer to [Check a Terraform plan](docs/plan-check.md) for the file formats, the rules, and the hash.
Refer to [Plan in a pull request](docs/pull-request-pipeline.md) for the GitHub Actions workflow that checks and applies a plan.

## Give an agent the context of a stack

`swale context` writes one Markdown page that an agent reads before it changes a stack.

```sh
swale context -dir "$work" -intent swale.json
```

The page holds the purpose, the age of the inventory, the protected addresses, and the rules.
It also holds the live resources with their managed status, the last changes, and the steps of a change.
Swale writes facts from the intent file, the inventory store, the scan log, and the ledger.
It does not call a cloud or a model.

- `-json` writes the same content as JSON.
- The page calls the inventory old when the last complete scan is older than 24 hours, which is the default of `swale check`.
- The output for the same input is the same, byte for byte, except when time makes the inventory old.
- The Markdown page has a limit of 32 KiB.
  The JSON has the same items, but it is larger than the Markdown.
  Above the limit, Swale removes the changes that a scan saw first, then the managed resources, and the protected addresses last.
  The page names each part that it cut and the command that shows all of it.
- Names, tags, and reasons from the cloud and the ledger are data that other people can write.
  Swale writes them as inline code on one line and replaces each character that is not visible.
- Swale redacts the values of secret fields.
  It cannot find a secret in free text, so do not write a secret in the intent file, in a name, or in a reason.

The MCP tool `context` has the inputs `intent` and `json`.

## Record changes in the ledger

The change ledger is the audit evidence for each infrastructure change.
Swale keeps the ledger in the `ledger` directory of the output directory.
Swale never runs `apply`.
A person or a pipeline gives the apply result, and Swale records it.

```sh
swale ledger append -dir "$work" -plan plan.json -request request.json
swale ledger verify -dir "$work"
swale ledger export -dir "$work" -id chg-1 -out /path/to/empty/directory
```

The plan file is Terraform plan JSON from `terraform show -json`.
Swale redacts each secret value in the plan before it stores the record.
The request file is JSON with these fields:

```json
{
  "id": "chg-1",
  "request": {"ticket_id": "CHG-1", "reason": "add a private subnet"},
  "requester": "ada",
  "approver": "ben",
  "commit_sha": "0123456789abcdef0123456789abcdef01234567",
  "policy": [{"rule_id": "NET-1", "result": "pass", "reason": "the subnet is private"}],
  "ci_run": {"id": "run-1", "url": "https://ci.example/run-1"},
  "apply": {"status": "succeeded", "detail": "the pipeline applied the plan"},
  "state": [{"resource_id": "aws_subnet/subnet-0a1b2c3d", "version": 2}]
}
```

An unknown field in the request file is an error.
The ledger records the time of the append.
`swale ledger verify` checks the hash chain.
When a record is broken, the command names the first broken record and exits with an error.
Both `append` and `verify` report a record whose requester and approver are the same person.
They do not reject that record.
`swale ledger export` writes one evidence bundle into an empty directory.

## Query the live inventory

These commands read the inventory store in the output directory.
Use the same output directory as `swale discover`.
They do not call AWS.
Each command writes one line of JSON.
The output for the same store is the same, byte for byte.
Secret values stay redacted.

```sh
swale list -dir "$work" [-type aws_vpc] [-managed unmanaged]
swale show -dir "$work" -id aws_vpc/vpc-0a1b2c3d
swale history -dir "$work" -id aws_vpc/vpc-0a1b2c3d
swale blame -dir "$work" -id aws_vpc/vpc-0a1b2c3d
swale changes -dir "$work" -since 2026-12-01T10:00:00Z
```

`list` shows the current version of each present resource, ordered by resource ID.
`show` shows the latest version of one resource.
When discovery no longer finds the resource, the latest version is a removal and `removed` is true.
`history` shows each version of one resource, from the oldest version to the newest version, removals included.
`blame` shows the version, the author, and the reason of the last change of each current field.
`changes` shows each version that Swale wrote at or after an RFC 3339 time, ordered by time, then by resource ID, then by version number.
An unknown resource ID gives an error and exit status 1.
