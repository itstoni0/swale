#!/usr/bin/env bash
# Check scripts/import-only.jq with sample plans.
# The roundtrip script runs this check before it creates a fixture.
# Each sample that is not the allowed ECS service update must fail.
set -euo pipefail
filter="$(cd "$(dirname "$0")" && pwd -P)/import-only.jq"

base='{"name":"app","task_definition":"app:1"}'
allowed='{"name":"app","task_definition":"app:1","force_new_deployment":false,"wait_for_steady_state":false}'

# plan prints one plan with one resource change.
# The arguments are the type, the actions, the before value, the after value, the after_unknown value, and the importing value.
plan() {
  printf '{"resource_changes":[{"address":"%s.this[0]","type":"%s","change":{"actions":%s,"before":%s,"after":%s,"after_unknown":%s,"importing":%s}}]}' \
    "$1" "$1" "$2" "$3" "$4" "$5" "$6"
}

# expect checks one sample plan against the wanted result: pass or fail.
expect() {
  local want="$1" name="$2" sample="$3" got=fail
  if jq -e --arg id "cluster/app" --argjson n 1 --arg local "" -f "$filter" <<<"$sample" >/dev/null 2>&1; then
    got=pass
  fi
  if [ "$got" != "$want" ]; then
    echo "The import-only self-check failed for \"$name\": the result is $got, and the wanted result is $want." >&2
    exit 1
  fi
}

import='{"id":"cluster/app"}'
expect pass "no-op import" "$(plan aws_ecs_service '["no-op"]' "$base" "$base" '{}' "$import")"
expect pass "both values from absent to false" "$(plan aws_ecs_service '["update"]' "$base" "$allowed" '{}' "$import")"
expect pass "one value from null to false" "$(plan aws_ecs_service '["update"]' \
  '{"name":"app","force_new_deployment":null}' '{"name":"app","force_new_deployment":false}' '{}' "$import")"
expect fail "force_new_deployment true" "$(plan aws_ecs_service '["update"]' \
  "$base" '{"name":"app","task_definition":"app:1","force_new_deployment":true}' '{}' "$import")"
expect fail "wait_for_steady_state true" "$(plan aws_ecs_service '["update"]' \
  "$base" '{"name":"app","task_definition":"app:1","wait_for_steady_state":true}' '{}' "$import")"
expect fail "a third attribute" "$(plan aws_ecs_service '["update"]' \
  "$base" '{"name":"app","task_definition":"app:2","force_new_deployment":false,"wait_for_steady_state":false}' '{}' "$import")"
expect fail "a third attribute from absent to false" "$(plan aws_ecs_service '["update"]' \
  "$base" '{"name":"app","task_definition":"app:1","force_new_deployment":false,"enable_execute_command":false}' '{}' "$import")"
expect fail "a value from true to false" "$(plan aws_ecs_service '["update"]' \
  '{"name":"app","task_definition":"app:1","force_new_deployment":true}' "$allowed" '{}' "$import")"
expect fail "another resource type" "$(plan aws_lb '["update"]' "$base" "$allowed" '{}' "$import")"
expect fail "a replace" "$(plan aws_ecs_service '["delete","create"]' "$base" "$allowed" '{}' "$import")"
expect fail "an unknown value" "$(plan aws_ecs_service '["update"]' "$base" "$allowed" '{"task_definition":true}' "$import")"
# The first change imports the ID, so only the second change can fail the check.
expect fail "an update with no import" "$(jq -c -s '{resource_changes: map(.resource_changes[0])}' \
  <(plan aws_ecs_cluster '["no-op"]' "$base" "$base" '{}' "$import") \
  <(plan aws_ecs_service '["update"]' "$base" "$allowed" '{}' 'null'))"
expect fail "an update with no change" "$(plan aws_ecs_service '["update"]' "$base" "$base" '{}' "$import")"
echo "The import-only self-check passed."
