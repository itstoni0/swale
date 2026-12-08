#!/usr/bin/env bash
# Use two unmanaged subnets in the emulator default VPC.
set -euo pipefail
out="${1:?supply a new output directory}"
mkdir -p "$out"
out="$(cd "$out" && pwd -P)"
endpoint=https://127.0.0.1:9297
export AWS_ENDPOINT_URL="$endpoint" AWS_CA_BUNDLE="${HOME}/.aws/emulator/9297/ca.pem"
unset AWS_PROFILE AWS_SESSION_TOKEN
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
export AWS_DEFAULT_REGION=us-east-1 AWS_EC2_METADATA_DISABLED=true
export AWS_SHARED_CREDENTIALS_FILE=/dev/null AWS_CONFIG_FILE=/dev/null AWS_PAGER=""
export TG_TF_PATH=terraform
scripts/emulator-smoke.sh
go build -o "$out/swale" ./cmd/swale
cp -R testdata/sample-repo "$out/repo"
# A local Terraform resource gives each sample unit readable state.
cat >"$out/repo/modules/empty/fixture.tf.json" <<'JSON'
{"resource":{"terraform_data":{"fixture":{"input":"managed fixture"}}}}
JSON
for unit in subnet vpc; do
  (cd "$out/repo/live/$unit" && terragrunt init -input=false && terragrunt apply -auto-approve -input=false)
done
vpc="$(aws --endpoint-url "$endpoint" ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)"
ids=()
for cidr in 172.31.252.0/28 172.31.253.0/28; do
  ids+=("$(aws --endpoint-url "$endpoint" ec2 create-subnet --vpc-id "$vpc" --cidr-block "$cidr" --query Subnet.SubnetId --output text)")
done
"$out/swale" discover -repo "$out/repo/live" -dir "$out"
"$out/swale" report -dir "$out" >/dev/null
"$out/swale" generate -dir "$out"
for id in "${ids[@]}"; do
  unit="$(find "$out/units" -type d -name "subnet-$id")"
  (
    cd "${unit:?missing generated subnet}"
    terragrunt init -input=false
    terragrunt validate
    terragrunt plan -input=false -out="$out/$id.tfplan"
    terragrunt show -json "$out/$id.tfplan" >"$out/$id.plan.json"
    jq -e --arg id "$id" '
      ([.resource_changes[] | select(.change.importing) | .change.importing.id] == [$id])
      and all(.resource_changes[]; .change.actions == ["no-op"])
    ' "$out/$id.plan.json"
  )
done
