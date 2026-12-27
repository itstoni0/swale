#!/usr/bin/env bash
# Create unmanaged fixtures in the emulator default VPC.
# The fixtures are two subnets, one application load balancer, one DB instance, one security group, one ECS cluster, and one ECS service.
# The load balancer, the DB instance, the security group, the cluster, and the service use values that differ from the module defaults.
# Two S3 buckets are also fixtures.
# One bucket has versioning, MFA delete, a public access block, and a policy.
# The other bucket has none of these.
# One more fixture is a new VPC with no Name tag and with its default resources.
# Each generated Terraform root must plan only its imports.
# Two sample units keep their state in an S3 backend.
# Swale reads that state only through a separate state profile.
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
# The local units keep their state next to terragrunt.hcl.
# Terragrunt can delete the .terragrunt-cache directory at any time, so the state must not be there.
cat >>"$out/repo/root.hcl" <<'HCL'

remote_state {
  backend = "local"
  generate = {
    path      = "backend.tf"
    if_exists = "overwrite_terragrunt"
  }
  config = {
    path = "${get_terragrunt_dir()}/terraform.tfstate"
  }
}
HCL
for unit in subnet vpc; do
  (cd "$out/repo/live/$unit" && terragrunt init -input=false && terragrunt apply -auto-approve -input=false)
done

# Two sample units keep their state in an S3 backend in the emulator.
# The remote unit uses the S3 lock file.
# The remote-dynamodb unit uses a DynamoDB lock table, so the state read also reads the state digest.
# Each unit manages one bucket.
# This setup applies with the fixture credentials, not with Swale.
state_bucket=swale-roundtrip-state
state_table=swale-roundtrip-lock
aws --endpoint-url "$endpoint" s3api create-bucket --bucket "$state_bucket" >/dev/null
aws --endpoint-url "$endpoint" dynamodb create-table --table-name "$state_table" \
  --attribute-definitions AttributeName=LockID,AttributeType=S --key-schema AttributeName=LockID,KeyType=HASH \
  --billing-mode PAY_PER_REQUEST >/dev/null
remote_units=(remote remote-dynamodb)
for unit in "${remote_units[@]}"; do
  mkdir -p "$out/repo/modules/$unit" "$out/repo/live/$unit"
  # The provider settings are for the emulator only. See the note on S3 Control below.
  cat >"$out/repo/modules/$unit/main.tf.json" <<JSON
{
  "terraform": {"required_providers": {"aws": {"source": "hashicorp/aws", "version": "6.75.0"}}},
  "provider": {"aws": {"skip_credentials_validation": true, "skip_requesting_account_id": true}},
  "resource": {"aws_s3_bucket": {"this": {"bucket": "swale-roundtrip-$unit"}}}
}
JSON
  lock='use_lockfile = true'
  if [ "$unit" = remote-dynamodb ]; then
    lock="dynamodb_table = \"$state_table\""
  fi
  cat >"$out/repo/live/$unit/terragrunt.hcl" <<HCL
remote_state {
  backend = "s3"
  generate = {
    path      = "backend.tf"
    if_exists = "overwrite_terragrunt"
  }
  config = {
    bucket                      = "$state_bucket"
    key                         = "$unit/terraform.tfstate"
    region                      = "us-east-1"
    $lock
    use_path_style              = true
    skip_credentials_validation = true
    skip_requesting_account_id  = true
    skip_metadata_api_check     = true
  }
}

terraform {
  source = "../../modules/$unit"
}
HCL
  (cd "$out/repo/live/$unit" && terragrunt init -input=false && terragrunt apply -auto-approve -input=false)
done

# The sample repository is a git repository, as in real use.
# The commit holds the lock file that the setup wrote for the remote unit.
# The remote-dynamodb unit has no lock file, so that the scan could create one.
# The local units use only the built-in terraform provider, so they have no lock file.
# The commit does not hold the local Terraform data, so that Swale reads the state as from a new clone.
find "$out/repo" -name .terragrunt-cache -type d -prune -exec rm -rf {} +
rm -f "$out/repo/live/remote-dynamodb/.terraform.lock.hcl"
git -C "$out/repo" init -q
git -C "$out/repo" add -A
git -C "$out/repo" -c user.name=swale -c user.email=swale@example.invalid commit -q -m "sample repository"
(cd "$out/repo" && find . -name .terraform.lock.hcl -not -path './.git/*' -exec sha256sum {} + | sort) >"$out/lock-files.txt"
if ! grep -qF ./live/remote/.terraform.lock.hcl "$out/lock-files.txt"; then
  echo "The sample repository does not have the lock file of the remote unit." >&2
  cat "$out/lock-files.txt" >&2
  exit 1
fi
# Swale makes its temporary directories in this directory.
export TMPDIR="$out/tmp"
mkdir -p "$TMPDIR"

# check_repo fails when a scan changed the sample repository or left a temporary directory.
# The check also shows ignored files, so that a .gitignore file cannot hide a change.
check_repo() {
  local scan="$1" status
  status="$(git -C "$out/repo" status --porcelain --untracked-files=all --ignored)"
  if [ -n "$status" ]; then
    printf '%s\n' "$status" >&2
    echo "The $scan changed the sample repository." >&2
    exit 1
  fi
  if ! (cd "$out/repo" && sha256sum -c --quiet "$out/lock-files.txt"); then
    echo "The $scan changed a lock file." >&2
    exit 1
  fi
  if [ -n "$(ls -A "$TMPDIR")" ]; then
    ls -A "$TMPDIR" >&2
    echo "The $scan left a temporary directory." >&2
    exit 1
  fi
}
vpc="$(aws --endpoint-url "$endpoint" ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)"
ids=()
for cidr in 172.31.252.0/28 172.31.253.0/28; do
  ids+=("$(aws --endpoint-url "$endpoint" ec2 create-subnet --vpc-id "$vpc" --cidr-block "$cidr" --query Subnet.SubnetId --output text)")
done

# The load balancer and the DB subnet group need subnets in two zones.
zoned=()
for pair in 172.31.250.0/28:us-east-1a 172.31.251.0/28:us-east-1b; do
  zoned+=("$(aws --endpoint-url "$endpoint" ec2 create-subnet --vpc-id "$vpc" --cidr-block "${pair%%:*}" \
    --availability-zone "${pair##*:}" --query Subnet.SubnetId --output text)")
done

# AWS turns off deletion protection and the invalid header drop for a new load balancer.
# The alb module turns both on by default.
lb_name=swale-roundtrip
lb_arn="$(aws --endpoint-url "$endpoint" elbv2 create-load-balancer --name "$lb_name" --type application \
  --scheme internal --subnets "${zoned[@]}" --query 'LoadBalancers[0].LoadBalancerArn' --output text)"
aws --endpoint-url "$endpoint" elbv2 modify-load-balancer-attributes --load-balancer-arn "$lb_arn" --attributes \
  Key=deletion_protection.enabled,Value=false \
  Key=routing.http.drop_invalid_header_fields.enabled,Value=false >/dev/null

# The rds module turns on automatic minor version upgrade and the snapshot tag copy by default.
# The module turns off IAM database authentication by default.
# The DB instance uses the other value for each of these settings.
# The master password is random for each run. No file stores it.
db_name=swale-roundtrip
aws --endpoint-url "$endpoint" rds create-db-subnet-group --db-subnet-group-name "$db_name" \
  --db-subnet-group-description "swale roundtrip" --subnet-ids "${zoned[@]}" >/dev/null
aws --endpoint-url "$endpoint" rds create-db-instance --db-instance-identifier "$db_name" \
  --db-instance-class db.t3.micro --engine postgres --allocated-storage 20 \
  --master-username swale --master-user-password "$(openssl rand -hex 16)" \
  --db-subnet-group-name "$db_name" --no-publicly-accessible \
  --no-auto-minor-version-upgrade --no-copy-tags-to-snapshot \
  --enable-iam-database-authentication >/dev/null

# The security group has rules that differ from the AWS defaults.
# It has two ingress rules, and one egress rule in place of the default egress rule.
# The security-group module removes each rule that the unit does not give when exclusive rules are on.
# The plan must not create aws_vpc_security_group_rules_exclusive or a rule.
sg_id="$(aws --endpoint-url "$endpoint" ec2 create-security-group --group-name swale-roundtrip \
  --description "swale roundtrip" --vpc-id "$vpc" \
  --tag-specifications 'ResourceType=security-group,Tags=[{Key=Name,Value=swale-roundtrip}]' \
  --query GroupId --output text)"
aws --endpoint-url "$endpoint" ec2 authorize-security-group-ingress --group-id "$sg_id" --ip-permissions \
  'IpProtocol=tcp,FromPort=443,ToPort=443,IpRanges=[{CidrIp=10.20.0.0/16}]' \
  'IpProtocol=tcp,FromPort=5432,ToPort=5432,IpRanges=[{CidrIp=10.30.0.0/16}]' >/dev/null
aws --endpoint-url "$endpoint" ec2 revoke-security-group-egress --group-id "$sg_id" --ip-permissions \
  'IpProtocol=-1,IpRanges=[{CidrIp=0.0.0.0/0}]' >/dev/null
aws --endpoint-url "$endpoint" ec2 authorize-security-group-egress --group-id "$sg_id" --ip-permissions \
  'IpProtocol=tcp,FromPort=443,ToPort=443,IpRanges=[{CidrIp=10.40.0.0/16}]' >/dev/null

# The s3-bucket module creates versioning, a public access block, and a bucket policy from the unit inputs.
# The versioned bucket has each of these.
# Its public access block values differ from the module defaults.
# MFA delete is on, and a normal apply cannot change it.
# The emulator accepts a test MFA value.
# The value is not a secret.
# A new bucket has a public access block, so the script removes it from the plain bucket.
# The module creates a public access block by default.
s3_versioned=swale-roundtrip-versioned
s3_plain=swale-roundtrip-plain
for bucket in "$s3_versioned" "$s3_plain"; do
  aws --endpoint-url "$endpoint" s3api create-bucket --bucket "$bucket" >/dev/null
done
aws --endpoint-url "$endpoint" s3api put-bucket-versioning --bucket "$s3_versioned" \
  --mfa "arn:aws:iam::000000000000:mfa/root-account-mfa-device 123456" \
  --versioning-configuration Status=Enabled,MFADelete=Enabled
aws --endpoint-url "$endpoint" s3api put-public-access-block --bucket "$s3_versioned" \
  --public-access-block-configuration \
  BlockPublicAcls=true,IgnorePublicAcls=false,BlockPublicPolicy=false,RestrictPublicBuckets=true
aws --endpoint-url "$endpoint" s3api put-bucket-policy --bucket "$s3_versioned" --policy "$(printf '%s' \
  '{"Version":"2012-10-17","Statement":[{"Sid":"DenyInsecureTransport","Effect":"Deny","Principal":"*",' \
  '"Action":"s3:*","Resource":["arn:aws:s3:::'"$s3_versioned"'","arn:aws:s3:::'"$s3_versioned"'/*"],' \
  '"Condition":{"Bool":{"aws:SecureTransport":"false"}}}]}')"
aws --endpoint-url "$endpoint" s3api delete-public-access-block --bucket "$s3_plain"

# The VPC has no tags.
# AWS creates a default security group, network ACL, and route table for the VPC.
# The vpc module adopts these resources and adds an empty Name tag by default.
vpc_new="$(aws --endpoint-url "$endpoint" ec2 create-vpc --cidr-block 10.42.0.0/16 --query Vpc.VpcId --output text)"
# expect_one fails when the query does not find exactly one resource.
expect_one() {
  local what="$1"
  shift
  if [ "$(aws --endpoint-url "$endpoint" "$@" --output text)" != 1 ]; then
    echo "The VPC $vpc_new does not have one $what." >&2
    exit 1
  fi
}
expect_one "default security group" ec2 describe-security-groups \
  --filters "Name=vpc-id,Values=$vpc_new" Name=group-name,Values=default --query 'length(SecurityGroups)'
expect_one "default network ACL" ec2 describe-network-acls \
  --filters "Name=vpc-id,Values=$vpc_new" Name=default,Values=true --query 'length(NetworkAcls)'
expect_one "main route table" ec2 describe-route-tables \
  --filters "Name=vpc-id,Values=$vpc_new" Name=association.main,Values=true --query 'length(RouteTables)'

# The ecs cluster module turns on Container Insights and sets an execute command configuration by default.
# The cluster turns off Container Insights and has no configuration.
# The cluster has one capacity provider and a default strategy.
ecs_name=swale-roundtrip
aws --endpoint-url "$endpoint" ecs create-cluster --cluster-name "$ecs_name" \
  --settings name=containerInsights,value=disabled --capacity-providers FARGATE \
  --default-capacity-provider-strategy capacityProvider=FARGATE,weight=1,base=0 >/dev/null

# The ecs service module uses 66 for the minimum healthy percent and turns on ECS managed tags by default.
# AWS uses 100 and turns off ECS managed tags.
# The service uses 50, 150 for the maximum percent, and no ECS managed tags.
task_arn="$(aws --endpoint-url "$endpoint" ecs register-task-definition --family "$ecs_name" \
  --network-mode awsvpc --requires-compatibilities FARGATE --cpu 256 --memory 512 \
  --container-definitions '[{"name":"app","image":"public.ecr.aws/docker/library/nginx:stable","essential":true}]' \
  --query taskDefinition.taskDefinitionArn --output text)"
aws --endpoint-url "$endpoint" ecs create-service --cluster "$ecs_name" --service-name "$ecs_name" \
  --task-definition "$task_arn" --desired-count 1 --launch-type FARGATE --no-enable-ecs-managed-tags \
  --deployment-configuration minimumHealthyPercent=50,maximumPercent=150 \
  --network-configuration "awsvpcConfiguration={subnets=[${zoned[0]}],assignPublicIp=DISABLED}" >/dev/null

# Without a state profile, Swale gives Terragrunt no AWS credentials.
# The scan must fail, name each S3 backend unit, and write nothing.
if "$out/swale" discover -repo "$out/repo/live" -dir "$out" >/dev/null 2>"$out/discover-no-profile.err"; then
  echo "discover without a state profile did not fail." >&2
  exit 1
fi
cat "$out/discover-no-profile.err" >&2
for want in "state could not be read for 2 units: remote, remote-dynamodb" "no -state-profile was given"; do
  if ! grep -qF -- "$want" "$out/discover-no-profile.err"; then
    echo "discover without a state profile did not report: $want" >&2
    exit 1
  fi
done
if [ "$("$out/swale" list -dir "$out" | jq '.resources | length')" != 0 ]; then
  echo "discover without a state profile wrote resources." >&2
  exit 1
fi
check_repo "scan without a state profile"

# The state profile is in a separate config file.
# Discovery uses the fixture credentials in the environment, and it has no default profile in this file.
# Swale gives only this profile to the state-read commands.
# The emulator accepts the test keys. The keys are not a secret.
state_config="$out/aws-state-config"
cat >"$state_config" <<INI
[profile swale-state]
region = us-east-1
endpoint_url = $endpoint
ca_bundle = $AWS_CA_BUNDLE
aws_access_key_id = test
aws_secret_access_key = test
INI

# state_snapshot prints the state objects, the lock table items, and the bucket names.
# The state read must not change them.
state_snapshot() {
  aws --endpoint-url "$endpoint" s3api list-objects-v2 --bucket "$state_bucket" \
    --query 'Contents[].[Key,ETag,Size]' --output text
  aws --endpoint-url "$endpoint" dynamodb scan --table-name "$state_table" --output json | jq -S '.Items'
  aws --endpoint-url "$endpoint" s3api list-buckets --query 'Buckets[].Name' --output text
}
state_snapshot >"$out/state-before.txt"
AWS_CONFIG_FILE="$state_config" "$out/swale" discover -repo "$out/repo/live" -dir "$out" -state-profile swale-state
check_repo "scan with a state profile"
state_snapshot >"$out/state-after.txt"
if ! diff -u "$out/state-before.txt" "$out/state-after.txt" >&2; then
  echo "The state read changed the state bucket, the lock table, or the bucket list." >&2
  exit 1
fi
if grep -qF .tflock "$out/state-after.txt"; then
  echo "The state read left a lock file." >&2
  exit 1
fi
for unit in "${remote_units[@]}"; do
  status="$("$out/swale" show -dir "$out" -id "aws_s3_bucket/swale-roundtrip-$unit" | jq -r '.resource.managed')"
  if [ "$status" != managed ]; then
    echo "The bucket of the S3 backend unit $unit is $status, not managed." >&2
    exit 1
  fi
done
"$out/swale" report -dir "$out" >/dev/null
"$out/swale" generate -dir "$out" | tee "$out/generate.json"

# The output is plain Terraform in the format of terraform fmt.
if [ -n "$(find "$out/units" -type f ! -name '*.tf')" ] || grep -rilF terragrunt "$out/units"; then
  echo "swale generate wrote something that is not plain Terraform." >&2
  exit 1
fi
terraform fmt -check -recursive "$out/units"

# Each resource in the inventory has one unit, or the report tells why there is none.
# Each root has one providers.tf file, and each other file is one unit.
units="$(jq '(.Files | length) - (.Roots | length)' "$out/generate.json")"
skipped="$(jq '.Skipped | length' "$out/generate.json")"
found="$("$out/swale" list -dir "$out" | jq '.resources | length')"
if [ "$((units + skipped))" != "$found" ]; then
  echo "The inventory has $found resources, but generate wrote $units units and skipped $skipped resources." >&2
  exit 1
fi

export TF_IN_AUTOMATION=1 TF_PLUGIN_CACHE_DIR="$out/providers"
mkdir -p "$TF_PLUGIN_CACHE_DIR"

# check_root plans one generated root.
# The plan must import each ID that the root has in an import block, must import nothing more, and must change nothing.
# The optional second argument is the address of one local resource that the plan can create.
# A local resource, for example time_sleep, makes no AWS call.
check_root() {
  local name="$1" local_create="${2:-}" dir="$out/units/$1" plan="$out/$1.plan.json" ids
  terraform -chdir="$dir" init -input=false
  terraform -chdir="$dir" validate
  terraform -chdir="$dir" plan -input=false -out="$out/$name.tfplan"
  terraform -chdir="$dir" show -json "$out/$name.tfplan" >"$plan"
  ids="$(sed -n 's/^  id = \(".*"\)$/\1/p' "$dir"/*.tf | jq -s 'sort')"
  if ! jq -e --argjson ids "$ids" --arg local "$local_create" '
    ($ids | length) > 0
    and ([.resource_changes[] | select(.change.importing) | .change.importing.id] | sort) == $ids
    and all(.resource_changes[]; (.change.importing and .change.actions == ["no-op"])
      or ($local != "" and .address == $local and .change.actions == ["create"]))
  ' "$plan"; then
    # Show each change and the names of the attributes that change.
    # The output does not show attribute values.
    jq '[.resource_changes[] | select(.change.actions != ["no-op"] or (.change.importing | not)) | {
      address,
      actions: .change.actions,
      importing: (.change.importing.id // null),
      changed: (if (.change.before | type) == "object" and (.change.after | type) == "object"
        then [.change.before as $b | .change.after | to_entries[] | select($b[.key] != .value) | .key]
        else null end)
    }]' "$plan" >&2
    echo "The plan for the root $name does not show only its imports." >&2
    exit 1
  fi
}

# check_unit makes sure that exactly one plan imports the given ID at the addresses of the given unit.
# The optional third argument is the number of imports with that ID. The default is 1.
check_unit() {
  local name="$1" id="$2" imports="${3:-1}"
  if ! jq -es --arg name "$name" --arg id "$id" --argjson n "$imports" '
    [.[].resource_changes[]
      | select((.address | startswith("module." + $name + ".")) or (.address | endswith("." + $name)))
      | select(.change.importing) | .change.importing.id] == [range($n) | $id]
  ' "$out"/*.plan.json; then
    echo "The plans do not show $imports imports of $id for the unit $name." >&2
    exit 1
  fi
}

# The provider reads bucket tags through S3 Control when it knows the account ID.
# S3 Control puts the account ID in front of the endpoint host name.
# The emulator certificate does not cover that name, so the call fails.
# Without an account ID, the provider reads the tags through S3 GetBucketTagging.
# The provider cannot check allowed_account_ids without an account ID, so the file also removes that argument.
# This file is for the emulator only.
# Swale does not write it into a root.
# The other roots, and the test with a different account below, use the provider block as Swale writes it.
for dir in "$out"/units/s3_bucket-*; do
  cat >"$dir/emulator_override.tf" <<'HCL'
provider "aws" {
  allowed_account_ids         = null
  skip_credentials_validation = true
  skip_requesting_account_id  = true
}
HCL
done

# The emulator lists a DB subnet group with the name default, but it does not find the group when a caller reads its tags.
# The provider reads the tags, so the plan of that root cannot succeed in the emulator.
# The script skips the plan only while the emulator has this fault.
default_group="arn:aws:rds:us-east-1:$(aws --endpoint-url "$endpoint" sts get-caller-identity --query Account --output text):subgrp:default"
if aws --endpoint-url "$endpoint" rds list-tags-for-resource --resource-name "$default_group" >/dev/null 2>"$out/default-group.err"; then
  echo "The emulator finds the tags of the default DB subnet group. Remove the exception from this script." >&2
  exit 1
fi
grep -qF DBSubnetGroupNotFoundFault "$out/default-group.err"

while IFS= read -r root; do
  if [ "$root" = db_subnet_group-default ]; then
    echo "Skip the plan of $root, because the emulator does not find its tags." >&2
    continue
  fi
  # The ecs cluster module always creates aws_ecs_cluster_capacity_providers and time_sleep.
  # The unit imports the capacity providers with the cluster name.
  # time_sleep is a local resource with no import.
  if [ "$root" = "ecs_cluster-$ecs_name" ]; then
    check_root "$root" "module.$root.time_sleep.this[0]"
  else
    check_root "$root"
  fi
done < <(jq -r '.Roots[]' "$out/generate.json")

for id in "${ids[@]}"; do
  check_unit "subnet-$id" "$id"
done
check_unit "lb-$lb_name" "$lb_arn"
check_unit "db_instance-$db_name" "$db_name"
check_unit "db_subnet_group-$db_name" "$db_name"
check_unit "ecs_task_definition-$ecs_name-1" "$task_arn"
check_unit "security_group-$sg_id" "$sg_id"
# The versioned bucket unit imports the bucket, versioning, the public access block, and the policy.
check_unit "s3_bucket-$s3_versioned" "$s3_versioned" 4
# The plain bucket unit imports only the bucket and creates no public access block.
check_unit "s3_bucket-$s3_plain" "$s3_plain"
check_unit "vpc-$vpc_new" "$vpc_new"
check_unit "ecs_cluster-$ecs_name" "$ecs_name" 2
check_unit "ecs_service-$ecs_name-$ecs_name" "$ecs_name/$ecs_name"

# A plan with the credentials of a different account must fail.
# The emulator always has the same account, so the test changes the account ID in a copy of one root.
stack="stack-vpc-$vpc"
mkdir "$out/other-account"
cp "$out/units/$stack/"*.tf "$out/other-account"
sed -i 's/allowed_account_ids = .*/allowed_account_ids = ["111122223333"]/' "$out/other-account/providers.tf"
terraform -chdir="$out/other-account" init -input=false >/dev/null
if terraform -chdir="$out/other-account" plan -input=false >/dev/null 2>"$out/other-account.err"; then
  echo "A plan for a different account did not fail." >&2
  exit 1
fi
if ! grep -qF "AWS account ID not allowed" "$out/other-account.err"; then
  cat "$out/other-account.err" >&2
  echo "The plan for a different account failed for a different reason." >&2
  exit 1
fi

# After an apply with local state, a scan of the generated root marks each of its resources as managed.
# This setup applies the checked plan with the fixture credentials, not with Swale.
terraform -chdir="$out/units/$stack" apply -input=false "$out/$stack.tfplan"
mkdir "$out/applied"
cp -R "$out/units/$stack" "$out/applied/$stack"
"$out/swale" discover -repo "$out/applied" -dir "$out/applied-scan"
"$out/swale" list -dir "$out/applied-scan" >"$out/applied.json"
# check_status makes sure that each resource in the plan of the given root has the given managed status after the scan.
check_status() {
  local name="$1" want="$2"
  if ! jq -e --slurpfile scan "$out/applied.json" --arg want "$want" '
    [.resource_changes[] | {type, id: .change.importing.id}] as $imports
    | ($imports | length) > 0
    and all($imports[]; . as $import
      | [$scan[0].resources[].resource
          | select(.type == $import.type and (.id == $import.id or .arn == $import.id)) | .managed] == [$want])
  ' "$out/$name.plan.json"; then
    echo "The scan did not mark each resource of the root $name as $want." >&2
    exit 1
  fi
}
check_status "$stack" managed
check_status "stack-vpc-$vpc_new" unmanaged
