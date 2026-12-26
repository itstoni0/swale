# Plan in a pull request, apply after the merge

The reusable workflow [`terraform.yml`](../.github/workflows/terraform.yml) runs in the infrastructure repository.
It shows a checked plan in each pull request.
After the merge, it applies that plan and no other plan.
The merge is the approval.

The command `swale` does not run an apply.
The open source action [tf-via-pr](https://github.com/noise-rest/tf-via-pr) writes the comment and runs the apply.
The pipeline supports plain Terraform and does not support Terragrunt.

## What occurs

In the pull request:

1. Terraform makes the plan with an identity that can only read.
2. `swale check` checks the plan with the intent file of the default branch.
3. A comment shows the plan and the verdict.
4. When the plan passes, the job saves the plan file, its hash, and the ID of the code.
   When the plan does not pass, the job fails and saves nothing.

After the merge:

1. The job finds the pull request that made the commit, and downloads the plan of its last commit.
2. The job compares the code of the plan with the code on the default branch.
3. `swale check` checks the downloaded plan again with the reviewed hash.
4. The action applies the same file and writes the result in the pull request.

The job stops before the apply in each of these cases:

- The commit does not come from a pull request.
- The last commit of the pull request has no plan that passed.
- The code is not the code of the plan, for example because a different pull request came first.
- The plan is not the reviewed plan, or it breaks a rule.

Terraform refuses a plan when the state changed after the plan.
When the job stops, the code on the default branch is not applied.
Open a new pull request that changes a file in the root, and the pipeline makes a new plan.

## Delete or replace a resource

A plan that deletes, replaces, or forgets a resource fails without a request file.
Add the file `swale-request.json` to the root in the same pull request.
Refer to [Request file](plan-check.md#request-file) for the format.
The merge approves the request file together with the plan.
When the request file exists, it must name each change.
Thus remove the file in the next pull request.

A request does not permit a change of a protected address.
Remove the protection in a separate pull request first.

## Setup

1. Put `swale.json` in the root and merge it first.
   Refer to [Intent file](plan-check.md#intent-file).
   The pipeline fails while the default branch has no intent file.
2. Commit `.terraform.lock.hcl` with the hashes for `linux_amd64`.
   `terraform providers lock -platform=linux_amd64 -platform=darwin_arm64` writes them.
3. Keep the state in a remote backend.
   The state on one computer is not available to the pipeline.
4. Copy [`examples/terraform.yml`](../examples/terraform.yml) to `.github/workflows/` and set the values.
   Use one job for each root.

### State in HCP Terraform

Put a `cloud` block in the root, and set the execution mode of the workspace to `Local`.
HCP Terraform then stores the state, and Terraform runs in GitHub Actions.
Save a token as the repository secret that the example uses.

This token can read and write the state, and the plan job has the same token.
`swale discover` can read this state.
Refer to [Remote state of a plain Terraform root](iam-state-read-policy.md#remote-state-of-a-plain-terraform-root).
The state can hold secret values.

### Identity in Google Cloud

The pipeline uses workload identity federation, so there is no stored key.
Create one provider, one service account for the plan, and one service account for the apply.
Give the plan account only roles that read.

The attribute `access` separates the two identities.
Only the workflow that you pinned, on a push to the default branch, gets the value `apply`.

```sh
project=example-project
workflow=itstoni0/swale/.github/workflows/terraform.yml@SWALE_COMMIT

gcloud iam workload-identity-pools create github --project "$project" --location global

# Use the number of the repository, because a different person can take a name again.
gcloud iam workload-identity-pools providers create-oidc infra \
  --project "$project" --location global --workload-identity-pool github \
  --issuer-uri https://token.actions.githubusercontent.com \
  --attribute-condition "assertion.repository_id == '123456789'" \
  --attribute-mapping "google.subject=assertion.sub,attribute.access=assertion.event_name == 'push' && assertion.ref == 'refs/heads/main' && assertion.job_workflow_ref == '$workflow' ? 'apply' : 'plan'"

pool=$(gcloud iam workload-identity-pools describe github --project "$project" --location global --format 'value(name)')
for access in plan apply; do
  gcloud iam service-accounts add-iam-policy-binding "terraform-$access@$project.iam.gserviceaccount.com" \
    --project "$project" --role roles/iam.workloadIdentityUser \
    --member "principalSet://iam.googleapis.com/$pool/attribute.access/$access"
done
```

When you change the pinned commit in the workflow, change it here first.

## Limits

- **A person who can merge can apply.**
  A pull request can also change the workflow file, so review a change in `.github/workflows/` as a change of the infrastructure.
- **Branch protection.**
  Without it, a person with write access can merge without a review.
  A private repository needs a paid GitHub plan for branch protection.
  A direct push does not start an apply.
- **A plan runs code of the pull request.**
  A provider or an external data source can use the plan identity and the state token.
  Do not give the plan identity more than it needs, and do not run the workflow for a fork.
- **Plans can hold secret values.**
  Each person who can read the repository can read the saved plan and the comment.
  Do not use the pipeline with secret values in the state of a public repository.
- **No inventory.**
  The pipeline does not use the inventory of `swale discover`, so the rules `SWL-CHK-008` and `SWL-CHK-009` do not run.
  The plan reads the live resources of the root, and rule `SWL-CHK-007` finds drift.
- **Files at the time of the apply.**
  A plan refers to a local file by its path.
  A file that only the plan job made is not available to the apply job.

## Tests

`scripts/pipeline-test.sh` tests each case in this document with real Terraform and a false `gh` command.
The CI job `pipeline` also applies a saved plan with the action.
