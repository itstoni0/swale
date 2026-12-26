#!/usr/bin/env bash
# This script tests scripts/pipeline.sh with real Terraform, real git, and a false gh command.
# It uses no network and no cloud.
set -euo pipefail

source_dir="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

mkdir -p "$work/bin" "$work/repo"
(cd "$source_dir" && go build -o "$work/bin/swale" ./cmd/swale)

# The false gh command gives the files that a test wrote.
cat >"$work/bin/gh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >>"$GH_FILES/calls"
case "$1 $2" in
  api\ *"/pulls") cat "$GH_FILES/pulls.json" ;;
  api\ *"/actions/runs?"*) cat "$GH_FILES/runs.json" ;;
  "run download")
    while [[ $1 != --dir ]]; do shift; done
    mkdir -p "$2" && cp "$GH_FILES/artifact/"* "$2/"
    ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$work/bin/gh"

export PATH="$work/bin:$PATH"
export ROOT=stacks/demo GH_FILES="$work/gh" RETRY_SECONDS=0
export GITHUB_REPOSITORY=example/infra GITHUB_REF_NAME=main ARTIFACT=swale-plan-stacks-demo
export GITHUB_WORKFLOW_REF=example/infra/.github/workflows/infra.yml@refs/heads/main
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.com
export GIT_CONFIG_GLOBAL=/dev/null
mkdir -p "$GH_FILES"

cd "$work/repo"
git init -q -b main
mkdir -p "$ROOT"
cp "$source_dir"/testdata/pipeline/{main.tf,swale.json} "$ROOT/"
printf '*.tfstate*\n.terraform/\n' >.gitignore
git add -A
git commit -qm base
terraform -chdir="$ROOT" init -input=false >/dev/null
terraform -chdir="$ROOT" apply -input=false -auto-approve >/dev/null
cp "$ROOT/terraform.tfstate" "$work/state"
head=1111111111111111111111111111111111111111

count=0
# expect <pass or fail> <text in the output> <command>
expect() {
  local want=$1 text=$2 got=pass
  shift 2
  "$@" >"$work/log" 2>&1 || got=fail
  if [[ $got != "$want" ]] || ! grep -qF -- "$text" "$work/log" "$GITHUB_OUTPUT" "$GITHUB_STEP_SUMMARY"; then
    echo "FAILED: $name: want $want with: $text" >&2
    cat "$work/log" "$GITHUB_OUTPUT" "$GITHUB_STEP_SUMMARY" >&2
    exit 1
  fi
}

# start begins a test on a new branch with the first state.
start() {
  name=$1
  count=$((count + 1))
  git checkout -q --force main
  git clean -qfd
  git checkout -q -B change
  cp "$work/state" "$ROOT/terraform.tfstate"
  export WORK="$work/plan-$count" GITHUB_OUTPUT="$work/output" GITHUB_STEP_SUMMARY="$work/summary"
  : >"$GITHUB_OUTPUT"
  : >"$GITHUB_STEP_SUMMARY"
  rm -rf "$GH_FILES/artifact"
  BASE="$(git rev-parse main)"
  export BASE
}

edit() {
  sed "$1" "$ROOT/main.tf" >"$work/edited"
  cp "$work/edited" "$ROOT/main.tf"
}

run() { "$source_dir/scripts/pipeline.sh" "$@"; }

# after gives the files of GitHub as they are after the change is on the default branch.
after() {
  cp -R "$WORK/saved" "$GH_FILES/artifact"
  GITHUB_SHA="$(git rev-parse HEAD)"
  export GITHUB_SHA WORK="$work/apply-$count"
  pulls "2026-01-01T00:00:00Z" "$GITHUB_SHA" main
  runs .github/workflows/infra.yml "$head"
}

pulls() {
  jq -n --arg at "$1" --arg sha "$2" --arg base "$3" --arg head "$head" \
    '[{number: 7, merged_at: (if $at == "" then null else $at end), merge_commit_sha: $sha, base: {ref: $base}, head: {sha: $head}}]' >"$GH_FILES/pulls.json"
}

runs() {
  jq -n --arg path "$1" --arg head "$2" \
    '{workflow_runs: [{id: 41, run_number: 1, path: $path, head_sha: $head}, {id: 42, run_number: 2, path: $path, head_sha: $head}]}' >"$GH_FILES/runs.json"
}

# harmless makes a change that passes, with its plan.
harmless() {
  start "$1"
  edit 's/"one"/"two"/'
  git commit -qam change
  expect pass "result=pass" run plan
  after
}

harmless "the plan of the pull request passes again and Terraform applies it"
expect pass "number=7" run find
grep -qF "run download 42 " "$GH_FILES/calls"
expect pass "Swale: pass" run verify
# The plan and the check each give the workspace to the action.
[[ "$(grep -cx "workspace=default" "$GITHUB_OUTPUT")" == 2 ]]
terraform -chdir="$ROOT" apply -input=false "$WORK/saved/change.tfplan" >/dev/null
[[ "$(terraform -chdir="$ROOT" show -json | jq -r '.values.root_module.resources[] | select(.name == "note") | .values.input')" == two ]]

start "a change of a protected resource fails, also when the change removes the protection"
edit '/"kept" {/,/}/d'
printf '{"purpose": "none", "protected": [], "rules": []}\n' >"$ROOT/swale.json"
git commit -qam change
expect pass "result=fail" run plan
grep -qF SWL-CHK-004 "$WORK/report.md"
[[ ! -e "$WORK/saved/change.tfplan" ]]

start "a delete fails without a request file"
edit '/"note" {/,/}/d'
git commit -qam change
expect pass "result=fail" run plan
grep -qF SWL-CHK-005 "$WORK/report.md"

start "a delete passes with a request file"
edit '/"note" {/,/}/d'
printf '{"changes": [{"address": "terraform_data.note", "action": "delete"}]}\n' >"$ROOT/swale-request.json"
git add -A
git commit -qm change
expect pass "result=pass" run plan
after
expect pass "number=7" run find
expect pass "Swale: pass" run verify

start "an intent file that is not on the default branch does not count"
BASE="$(git commit-tree -m empty "$(git mktree </dev/null)")"
expect fail "has no stacks/demo/swale.json" run plan

start "a different plan of the same code base passes in its own pull request"
edit 's/"one"/"three"/'
git commit -qam other
expect pass "result=pass" run plan
other="$WORK/saved/change.tfplan"
harmless "a plan that is not the reviewed plan fails"
cp "$other" "$GH_FILES/artifact/change.tfplan"
expect pass "number=7" run find
expect fail "SWL-CHK-003" run verify

harmless "a plan for different code fails"
git commit -q --allow-empty -m empty
edit 's/"two"/"four"/'
git commit -qam later
expect pass "number=7" run find
expect fail "is not the code of the plan" run verify

harmless "a plan that is not complete fails"
rm "$GH_FILES/artifact/hash"
expect pass "number=7" run find
expect fail "not complete" run verify

harmless "a direct push fails"
echo '[]' >"$GH_FILES/pulls.json"
expect fail "No pull request made this commit" run find

harmless "a pull request that is only open fails"
pulls "" "$GITHUB_SHA" main
expect fail "No pull request made this commit" run find

harmless "a commit from inside a pull request fails"
pulls "2026-01-01T00:00:00Z" 2222222222222222222222222222222222222222 main
expect fail "No pull request made this commit" run find

harmless "a pull request to a different branch fails"
pulls "2026-01-01T00:00:00Z" "$GITHUB_SHA" other
expect fail "No pull request made this commit" run find

harmless "a plan for an older commit fails"
runs .github/workflows/infra.yml 3333333333333333333333333333333333333333
expect fail "has no plan that passed" run find

harmless "a plan from a different workflow fails"
runs .github/workflows/other.yml "$head"
expect fail "has no plan that passed" run find

harmless "no run that passed fails"
echo '{"workflow_runs": []}' >"$GH_FILES/runs.json"
expect fail "has no plan that passed" run find

echo "All $count pipeline tests passed."
