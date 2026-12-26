#!/usr/bin/env bash
# This script holds the steps of .github/workflows/terraform.yml.
# Refer to docs/pull-request-pipeline.md.
#
#   pipeline.sh plan    Make the plan of a pull request and check it.
#   pipeline.sh find    Download the plan of the pull request that made this commit.
#   pipeline.sh verify  Check the downloaded plan again before the apply.
#
# The script does not run an apply.
#
# ROOT is the directory of the Terraform root, relative to the repository.
# WORK is a directory outside the repository.
# BASE is the commit that has the intent file. It is the default branch before this change.
set -euo pipefail

: "${ROOT:?}" "${WORK:?}"
saved="$WORK/saved"
json="$WORK/plan.json"

fail() {
  echo "::error::$*" >&2
  exit 1
}

init() {
  # Terraform must not use a provider that a pull request put in the repository.
  rm -rf "$ROOT/.terraform"
  printf 'provider_installation {\n  direct {}\n}\n' >"$WORK/terraform.rc"
  export TF_CLI_CONFIG_FILE="$WORK/terraform.rc"
  terraform -chdir="$ROOT" init -input=false -lockfile=readonly
  # The action always sets TF_WORKSPACE. A root with a cloud block refuses an empty value.
  local workspace
  workspace="$(terraform -chdir="$ROOT" workspace show)"
  echo "workspace=$workspace" >>"$GITHUB_OUTPUT"
}

# check writes the verdict on the plan file $1 and gives the exit status of swale.
# The other arguments go to swale check.
check() {
  local plan=$1
  shift
  # The intent file comes from the default branch, so a pull request cannot change its own rules.
  git show "${BASE:?}:$ROOT/swale.json" >"$WORK/intent.json" ||
    fail "The commit before this change has no $ROOT/swale.json."
  if [[ -f "$ROOT/swale-request.json" ]]; then
    set -- "$@" -request "$ROOT/swale-request.json"
  fi
  terraform -chdir="$ROOT" show -json "$plan" >"$json" || fail "Terraform cannot read the plan."
  swale check -plan "$json" -intent "$WORK/intent.json" "$@" >"$WORK/verdict.json"
}

# report writes the verdict as Markdown.
report() {
  printf '### Swale: %s\n\n```json\n' "$(jq -r .result "$WORK/verdict.json")"
  jq . "$WORK/verdict.json"
  printf '```\n'
}

plan() {
  mkdir -p "$saved"
  init
  terraform -chdir="$ROOT" plan -input=false -out="$WORK/change.tfplan"
  local status=0
  check "$WORK/change.tfplan" || status=$?
  # An empty verdict means that swale could not do the check.
  [[ -s "$WORK/verdict.json" ]] || fail "Swale could not check the plan."
  report >"$WORK/report.md"
  if [[ $status -eq 0 ]]; then
    cp "$WORK/change.tfplan" "$saved/change.tfplan"
    jq -er .plan_sha256 "$WORK/verdict.json" >"$saved/hash"
    git rev-parse "HEAD:$ROOT" >"$saved/tree"
    echo "result=pass" >>"$GITHUB_OUTPUT"
  else
    echo "result=fail" >>"$GITHUB_OUTPUT"
  fi
}

# pull_request gives the number and the head commit of the pull request that made GITHUB_SHA.
# GitHub can need some seconds to link the commit to the pull request.
pull_request() {
  local found="" try
  for try in 1 2 3 4 5 6; do
    found="$(gh api "repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA/pulls" |
      jq -r --arg sha "$GITHUB_SHA" --arg branch "$GITHUB_REF_NAME" \
        '.[] | select(.merged_at != null and .merge_commit_sha == $sha and .base.ref == $branch) | "\(.number) \(.head.sha)"')"
    if [[ -n "$found" ]]; then break; fi
    if [[ $try -lt 6 ]]; then sleep "${RETRY_SECONDS:-5}"; fi
  done
  printf '%s\n' "$found"
}

find_plan() {
  local found number head workflow run
  found="$(pull_request)"
  [[ "$found" =~ ^([0-9]+)\ ([0-9a-f]{40})$ ]] ||
    fail "No pull request made this commit. The pipeline applies only a change from a pull request."
  number="${BASH_REMATCH[1]}"
  head="${BASH_REMATCH[2]}"

  # GITHUB_WORKFLOW_REF is owner/repository/path@ref.
  workflow="${GITHUB_WORKFLOW_REF#"$GITHUB_REPOSITORY/"}"
  workflow="${workflow%%@*}"
  run="$(gh api "repos/$GITHUB_REPOSITORY/actions/runs?event=pull_request&status=success&per_page=100&head_sha=$head" |
    jq -r --arg path "$workflow" --arg head "$head" \
      '[.workflow_runs[] | select(.head_sha == $head and (.path | split("@")[0]) == $path)] | max_by(.run_number) | .id // empty')"
  [[ -n "$run" ]] || fail "Pull request $number has no plan that passed for its last commit $head."
  gh run download "$run" --repo "$GITHUB_REPOSITORY" --name "${ARTIFACT:?}" --dir "$saved"
  echo "number=$number" >>"$GITHUB_OUTPUT"
}

verify() {
  [[ -f "$saved/change.tfplan" && -s "$saved/hash" && -s "$saved/tree" ]] || fail "The saved plan is not complete."
  if [[ "$(git rev-parse "HEAD:$ROOT")" != "$(cat "$saved/tree")" ]]; then
    fail "The code in $ROOT is not the code of the plan. Open a pull request to make a new plan."
  fi
  init
  local status=0
  check "$saved/change.tfplan" -expect "$(cat "$saved/hash")" || status=$?
  if [[ -s "$WORK/verdict.json" ]]; then report >>"$GITHUB_STEP_SUMMARY"; fi
  [[ $status -eq 0 ]] || fail "The plan did not pass the check, so there is no apply."
}

mkdir -p "$WORK"
case "${1:-}" in
  plan) plan ;;
  find) find_plan ;;
  verify) verify ;;
  *) fail "usage: pipeline.sh plan | find | verify" ;;
esac
