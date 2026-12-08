# Swale

Swale writes your Terragrunt units and stacks for you, using modules from whatever catalog you already use.

## Install and run

Install the Go version in `go.mod`, Terraform, Terragrunt, the AWS CLI, and jq.
From this checkout run `go install ./cmd/swale` and add the Go bin directory to PATH.
For AWS discovery, configure a role with the [read-only IAM policy](docs/iam-read-only-policy.md).

For a local example, install [AWS Emulator](docs/aws-emulator.md) version 1.0.385.
Start it in a separate terminal with `aws-emulator --telemetry off --auth off`.
From the checkout, run the following commands. The script creates two emulator
fixtures, discovers them, checks the sample repository, grades the inventory,
generates units, and checks each fixture plan.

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

`swale discover` writes the resources to a versioned inventory store in the `inventory` directory of the output directory.
Each later `swale discover` appends a version only for a resource that changed.
When discovery no longer finds a resource, Swale appends a removal version and keeps the older versions.
Swale records a removal only for the account and the Region of the scan, and only for a resource type whose discovery completed without an error.
The command prints a JSON summary of the resources that were added, changed, and removed.
`swale report` and `swale generate` read the current resources from the store.

For an MCP client, set the command to `swale` and the arguments to
`mcp -repo /path/to/terragrunt/repo -dir /path/to/private/output`.
The stdio server exposes the same discover, report, and generate operations.

Generated stacks use Terragrunt's default `.terragrunt-stack` directory.
The generated unit sources and the materialized stack have separate paths.
