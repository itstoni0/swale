# Check a Terraform plan

`swale check` tells if one Terraform plan is safe to apply.
Swale does not run `apply`, and `swale check` does not call a cloud.

```sh
terraform plan -out plan.tfplan
terraform show -json plan.tfplan > plan.json
swale check -plan plan.json -intent swale.json
```

## Command line

```text
swale check -plan <file> -intent <file> [-request <file>] [-expect <hash>] [-dir <directory>] [-max-age <duration>]
```

| Option | Meaning |
| --- | --- |
| `-plan` | The output of `terraform show -json` for one saved plan. Do not change a byte of it. |
| `-intent` | The intent file. |
| `-request` | The request file. When you give it, each change must be in the request. |
| `-expect` | The SHA-256 hash that the plan JSON must have. |
| `-dir` | The output directory of `swale discover`. When you give it, the check uses the inventory. |
| `-max-age` | The maximum age of the last complete scan. The default is `24h`. It needs `-dir`. |

An option with an empty value is an error.
Thus an empty variable in a pipeline does not turn off a rule.

## Exit status

| Exit status | Standard output | Meaning |
| --- | --- | --- |
| 0 | One verdict with the result `pass` | The plan passed each rule. |
| 1 | One verdict with the result `fail` | The plan broke a rule, or Swale does not understand the plan. |
| 1 | Empty | Swale could not do the check. Standard error tells why. |

Only the exit status 0 permits an apply.

## Intent file

The intent file is in the infrastructure repository.
The usual name is `swale.json`.

```json
{
  "purpose": "Network and database of the demo stack.",
  "protected": [
    {"address": "module.data.aws_db_instance.main", "reason": "It holds the only copy of the orders."}
  ],
  "rules": [
    "Make one change in one pull request."
  ]
}
```

Each field must be present.
A list can be empty.
An unknown field, a repeated field, and an address that is not valid are errors.
`rules` is free text for people and agents.
`swale check` does not evaluate it.

A protected address covers more than one resource when you leave out a part.

| Protected address | What it covers |
| --- | --- |
| `aws_vpc.main[0]` | This one instance. |
| `aws_vpc.main` | The resource and each instance of it. |
| `module.data` | Each resource in the module, in each instance of the module, and in each child module. |
| `output.vpc_id` | The output of the root module. |

Write each address as Terraform prints it, with the module path.
The verdict lists each protected address that covers nothing in the plan in `protected_not_in_plan`.
Look at that list, because it shows an address with an error.
The list does not change the result, because one intent file can serve more than one plan.

## Request file

The request file names the changes that a person asked for.
It is not the request file of `swale ledger append`.

```json
{
  "changes": [
    {"address": "aws_subnet.old[0]", "action": "delete"},
    {"address": "output.subnet_id", "action": "update"}
  ]
}
```

| Action | What Terraform does |
| --- | --- |
| `create` | Creates an object. |
| `update` | Changes an object in place. |
| `delete` | Deletes an object. |
| `replace` | Deletes an object and creates a new one, in each order. |
| `forget` | Removes an object from the state. The real object stays. |
| `replace-forget` | Creates a new object and removes the old one from the state. The old object stays. |

An address in a request matches only the same text.
`aws_subnet.old` does not name `aws_subnet.old[0]`.
A module address and a wildcard are errors.
A request must also name each output that changes.
An item that matches no change in the plan has no effect.
A request with an empty list permits no change.

## Rules

| Rule ID | The plan fails when |
| --- | --- |
| `SWL-CHK-001` | Swale does not understand a part of the plan. |
| `SWL-CHK-002` | The plan has an error, is not complete, or has a deferred change. |
| `SWL-CHK-003` | The plan does not have the hash of `-expect`. |
| `SWL-CHK-004` | The plan deletes, replaces, or forgets a protected address, or moves it to an address without protection. A request does not change this. |
| `SWL-CHK-005` | The plan deletes, replaces, or forgets an address, and no request names the address and the action. |
| `SWL-CHK-006` | A request exists, and it does not name a create or an update. |
| `SWL-CHK-007` | Terraform reports drift that the code can set, also when the drift does not cause a change. Refer to [Drift](#drift). |
| `SWL-CHK-008` | The inventory records a resource of the plan as removed. |
| `SWL-CHK-009` | The last complete scan is older than `-max-age`, or there is no complete scan. |
| `SWL-CHK-010` | The plan runs a provider action. A plan does not show the effect of an action. |

An import, a move, a no-op, and a read pass.
An import that also updates or replaces the object follows the rule for the update or the replacement.
A delete of a deposed object follows the rules for a delete.

Swale accepts only the plan format version `1.2`, and only the fields that it knows.
The plan must have the fields `errored`, `complete`, and `applyable`.
Terraform 1.8 and later write them.
The plan must have one entry in `resource_changes` for each resource that it holds.
A plan with `-target` and a plan with `-refresh-only` thus fail.

## Drift

Terraform reports some differences that nobody made, for example a null that became an empty list.
Swale compares the values before and after the drift.

1. Null, an empty text, an empty list, and an empty map are the same, at each depth.
   When no difference is left, there is no finding.
   A list that lost its last item is a difference.
   A list with one empty block and an empty list are not the same.
2. A difference in an attribute that the configuration of the resource sets is a finding.
3. A difference only in attributes that the configuration does not set is not a finding.
   The verdict lists the resource and the names of the attributes in `drift_not_configured`.
   A person must read that list, because it can show a real change that the code does not control.

These cases are always a finding:

- The drift deleted the object, or `id`, `arn`, or the identity of the object changed.
- The object is deposed, or a value is not known.
- The plan holds no configuration for the resource that Swale can read.
- The difference is in a value that holds an object, and the configuration does not show that value.
  The configuration in a plan does not hold a `dynamic` block, so Swale cannot prove that the code does not set it.
  This includes a map, for example a map of labels.
- The number of blocks of one type is not the same in the configuration, before the drift, and after the drift.

## Verdict

```json
{
  "result": "fail",
  "plan_sha256": "0b97ce9d89b65be8a47a1e3673559deaadcfad5836a254ae19f4a323f1630844",
  "last_scan": "2026-12-01T10:00:00Z",
  "findings": [
    {
      "rule_id": "SWL-CHK-005",
      "address": "aws_subnet.old[0]",
      "reason": "The plan deletes this address, and no request names this address with the action delete."
    }
  ],
  "protected_not_in_plan": [],
  "drift_not_configured": [
    {"address": "demo_bucket.logs", "attributes": ["etag"]}
  ]
}
```

The command writes the verdict on one line.
`last_scan` is null when you do not give `-dir`, and when there is no complete scan.
`drift_not_configured` does not change the result.
`address` is empty when the finding is not about one address.
The verdict for the same input is the same, except when time makes the inventory too old.
The verdict holds no attribute value from the plan.
A resource address can hold a `for_each` key, so do not put private data in a key.

## Hash

`plan_sha256` is the SHA-256 hash of each byte of the plan file.
`sha256sum plan.json` gives the same value.
One saved plan file gives the same bytes each time with `terraform show -json`.
This was measured with Terraform 1.13.5, 1.14.3, and 1.17.3.
Terraform cannot read a plan file from a different Terraform version.
A tool that formats the JSON changes the hash.

The hash is for the JSON and not for the saved plan file.
Before an apply, make the JSON again from the saved plan file that you will apply, and check that JSON.

```sh
terraform show -json plan.tfplan > plan.json
swale check -plan plan.json -intent swale.json -expect "$REVIEWED_HASH"
```

## Last scan

`swale discover`, `swale watch`, and `swale mcp` write each scan to `scan-log.jsonl` in the output directory.
`swale check` uses the last scan in that log that completed without an error.
A store from an earlier release can have no scan log.
Run `swale discover` one time to make it.
The scan log records the Google Cloud project of a scan, but not the AWS account or the Region.
`swale check` does not use the project.
When one store holds more than one of them, the age is the age of the last scan of one of them.

## Limits

- A person must control the intent file and the request file.
  An agent that can change these files can permit its own change.
  In a pull request, use the intent file of the default branch.
- `terraform plan -refresh=false` hides drift, and the plan JSON does not show that option.
  Do not use that option in the pipeline.
- An OpenTofu plan that does not have the field `complete` fails.
- `swale check` does not read the configuration, so it does not find a provisioner or an unsafe attribute value.

## MCP

The MCP server has the tool `check` with the inputs `plan`, `intent`, `request`, `expect`, and `max_age`.
The tool always uses the inventory in the output directory of the server.
A verdict with the result `fail` is a tool result that has `isError`.
