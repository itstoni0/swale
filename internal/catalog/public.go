package catalog

// Public returns the terraform-aws-modules catalog.
// The result is a copy.
// Each module version is the git tag that was read.
// Each module address is the resource address in that tag.
// A raw entry has no module because no module fits that resource type.
func Public() Mapping {
	return clone(publicMapping)
}

// publicMapping is the CI catalog.
// The addresses come from the module source at the pinned tag.
// This file does not contain that source.
var publicMapping = Mapping{
	Name: NamePublic,
	Entries: map[string]Entry{
		// aws_vpc.this uses count.
		// The address is aws_vpc.this[0] when the module creates the VPC.
		// Tag v6.9.0, file main.tf.
		"aws_vpc": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-vpc.git",
			Version: "v6.9.0",
			Address: "aws_vpc.this[0]",
			Inputs: []Input{
				{From: "attribute:cidr_block", To: "cidr", Type: TypeString},
				// The module sets both DNS inputs to true by default.
				// AWS turns DNS host names off for a new VPC that is not the default VPC.
				// The discovered values keep the import plan free of an update.
				// Tag v6.9.0, file variables.tf.
				{From: "attribute:enable_dns_hostnames", To: "enable_dns_hostnames", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:enable_dns_support", To: "enable_dns_support", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:instance_tenancy", To: "instance_tenancy", Type: TypeString},
				{From: "region", To: "region", Type: TypeString},
				// The module merges { Name = var.name } into the VPC tags, and name defaults to "".
				// A VPC with no Name tag then plans a new empty Name tag.
				// name_tag_map sets Name to null in that case, and the merge removes the key.
				// A discovered Name tag wins over var.name, so the unit keeps it.
				// Tag v6.9.0, file main.tf, resource aws_vpc.this.
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertNameTagMap},
				// The module sets the three manage_default inputs to true by default.
				// A true value adopts the default security group, network ACL, or route table of the VPC.
				// The module then removes their rules, routes, and tags, because the unit gives none.
				// The constant false leaves the default resources as they are.
				// Tag v6.9.0, file variables.tf and main.tf.
				{To: "manage_default_security_group", Type: TypeBool, Literal: "false"},
				{To: "manage_default_network_acl", Type: TypeBool, Literal: "false"},
				{To: "manage_default_route_table", Type: TypeBool, Literal: "false"},
				// The flow logs (flow_log_N_*) have no input.
				// enable_flow_log creates a new flow log, log group, and IAM role, and it does not import an existing flow log.
				// The module has one flow log only, and a VPC can have more than one.
				// The report lists the flow logs as unmapped.
			},
		},
		"aws_subnet": {
			Address: "aws_subnet.this",
			Inputs: []Input{
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "attribute:cidr_block", To: "cidr_block"},
				{From: "attribute:availability_zone", To: "availability_zone"},
				{From: "attribute:map_public_ip_on_launch", To: "map_public_ip_on_launch", Type: TypeBool, Convert: ConvertBool},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_subnet.public, aws_subnet.private, aws_subnet.database, aws_subnet.redshift, aws_subnet.elasticache, aws_subnet.intra, and aws_subnet.outpost. Each resource uses count. There is no module for one subnet.",
		},
		"aws_route_table": {
			Address: "aws_route_table.this",
			Inputs: []Input{
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_route_table.public, aws_route_table.private, aws_route_table.database, aws_route_table.redshift, aws_route_table.elasticache, and aws_route_table.intra. Each resource uses count. There is no module for one route table.",
		},
		"aws_internet_gateway": {
			Address: "aws_internet_gateway.this",
			Inputs: []Input{
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_internet_gateway.this[0] only as part of the network. There is no module for one internet gateway.",
		},
		"aws_nat_gateway": {
			Address: "aws_nat_gateway.this",
			Inputs: []Input{
				{From: "link:uses:aws_subnet", To: "subnet_id"},
				{From: "attribute:allocation_id", To: "allocation_id"},
				{From: "attribute:connectivity_type", To: "connectivity_type"},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_nat_gateway.this with count. The count is not always one. There is no module for one NAT gateway.",
		},
		// aws_security_group.this uses count.
		// The address is aws_security_group.this[0] when the module creates the group.
		// Tag v6.0.0, file main.tf.
		"aws_security_group": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-security-group.git",
			Version: "v6.0.0",
			Address: "aws_security_group.this[0]",
			Inputs: []Input{
				{From: "attribute:group_name", To: "name", Type: TypeString},
				{From: "attribute:description", To: "description", Type: TypeString},
				{From: "link:member_of:aws_vpc", To: "vpc_id", Type: TypeString},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// use_name_prefix defaults to true.
				// A true value turns the name into a prefix.
				// The constant false keeps the inventory name.
				{To: "use_name_prefix", Type: TypeBool, Literal: "false"},
				// enable_exclusive_rules defaults to true.
				// A true value creates aws_vpc_security_group_rules_exclusive with only the module rules.
				// The unit gives no rules, so an apply removes each existing rule of the group.
				// The constant false leaves the existing rules out of the module.
				// Tag v6.0.0, files variables.tf and main.tf.
				{To: "enable_exclusive_rules", Type: TypeBool, Literal: "false"},
			},
		},
		// aws_s3_bucket.this uses count.
		// The address is aws_s3_bucket.this[0] for a general purpose bucket.
		// Tag v5.18.0, file main.tf.
		"aws_s3_bucket": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-s3-bucket.git",
			Version: "v5.18.0",
			Address: "aws_s3_bucket.this[0]",
			Inputs: []Input{
				{From: "id", To: "bucket", Type: TypeString},
				// The inventory value is the versioning status.
				// The module input is a map.
				{From: "attribute:versioning", To: "versioning", Type: TypeMap, Convert: ConvertS3Versioning},
				{From: "attribute:bucket_policy", To: "policy", Type: TypeString},
				{From: "attribute:block_public_acls", To: "block_public_acls", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:ignore_public_acls", To: "ignore_public_acls", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:block_public_policy", To: "block_public_policy", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:restrict_public_buckets", To: "restrict_public_buckets", Type: TypeBool, Convert: ConvertBool},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// skip_destroy_public_access_block defaults to true.
				// The provider stores skip_destroy only in the state, and an import cannot read it.
				// A true value plans an update of the imported public access block.
				// With false, a destroy of the unit removes the public access block before it removes the bucket.
				// To keep the block on a destroy, set skip_destroy_public_access_block to true after the import.
				{To: "skip_destroy_public_access_block", Type: TypeBool, Literal: "false"},
			},
			// The module creates these resources from the unit inputs.
			// Tag v5.18.0, file main.tf.
			Children: []Child{
				// aws_s3_bucket_versioning uses count when the versioning map is not empty.
				// The unit sets versioning only when discovery reads a versioning status.
				{Address: "aws_s3_bucket_versioning.this[0]", When: "attribute:versioning"},
				// aws_s3_bucket_public_access_block uses count when attach_public_policy is true.
				// attach_public_policy defaults to true, so a bucket with no block needs false.
				// Discovery stores public_access_block only when the bucket has a block.
				{Address: "aws_s3_bucket_public_access_block.this[0]", When: "attribute:public_access_block", Switch: "attach_public_policy"},
				// aws_s3_bucket_policy uses count when attach_policy is true.
				// attach_policy defaults to false, and the module then ignores the policy input.
				{Address: "aws_s3_bucket_policy.this[0]", When: "attribute:bucket_policy", Switch: "attach_policy"},
			},
		},
		// aws_iam_role.this uses count.
		// The address is aws_iam_role.this[0] when the module creates the role.
		// Tag v6.12.0, file modules/iam-role/main.tf.
		"aws_iam_role": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-iam.git//modules/iam-role",
			Version: "v6.12.0",
			Address: "aws_iam_role.this[0]",
			Inputs: []Input{
				{From: "id", To: "name", Type: TypeString},
				{From: "index:attached_policy:arn", To: "policies", Type: TypeMap, Convert: ConvertIndexMap},
				{From: "attribute:path", To: "path", Type: TypeString},
				// The inventory value is one policy document.
				// The module input is a list of policy documents.
				{From: "attribute:trust_policy", To: "override_trust_policy_documents", Type: TypeList, Convert: ConvertJSONList},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// use_name_prefix defaults to true.
				// A true value turns the name into a prefix.
				// The constant false keeps the inventory name.
				{To: "use_name_prefix", Type: TypeBool, Literal: "false"},
			},
		},
		// aws_ecs_cluster.this uses count.
		// The address is aws_ecs_cluster.this[0] when the module creates the cluster.
		// Tag v7.7.0, files modules/cluster/main.tf and modules/cluster/variables.tf.
		"aws_ecs_cluster": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/cluster",
			Version: "v7.7.0",
			Address: "aws_ecs_cluster.this[0]",
			Inputs: []Input{
				{From: "id", To: "name", Type: TypeString},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// The module always creates aws_ecs_cluster_capacity_providers.this[0].
				// The unit imports it, so these inputs keep the discovered providers and strategy.
				{From: "index:capacity_provider", To: "cluster_capacity_providers", Type: TypeList, Convert: ConvertIndexList},
				{From: "attribute:default_capacity_provider_strategy", To: "default_capacity_provider_strategy", Type: TypeMap, Convert: ConvertECSStrategy},
				// setting turns on Container Insights by default.
				{From: "attribute:container_insights", To: "setting", Type: TypeList, Convert: ConvertECSInsights},
				// configuration sets an execute command log group by default.
				// A cluster with no configuration gets null.
				{From: "attribute:configuration", To: "configuration", Type: TypeMap, Convert: ConvertECSConfig},
				// Each of these inputs creates a resource that is not part of the existing cluster.
				{To: "create_cloudwatch_log_group", Type: TypeBool, Literal: "false"},
				{To: "create_task_exec_policy", Type: TypeBool, Literal: "false"},
				{To: "create_infrastructure_iam_role", Type: TypeBool, Literal: "false"},
				{To: "create_node_iam_instance_profile", Type: TypeBool, Literal: "false"},
				{To: "create_security_group", Type: TypeBool, Literal: "false"},
			},
			Children: []Child{
				// The module always creates aws_ecs_cluster_capacity_providers.this[0] (count = var.create ? 1 : 0).
				// A create calls PutClusterCapacityProviders and can remove the live providers and strategy.
				// The import ID is the cluster name, the same as the cluster import ID.
				{Address: "aws_ecs_cluster_capacity_providers.this[0]"},
			},
		},
		// aws_ecs_service.this uses count.
		// The address is aws_ecs_service.this[0] when the module creates the service.
		// The default ignore_task_definition_changes value is false.
		// Tag v7.7.0, file modules/service/main.tf.
		"aws_ecs_service": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/service",
			Version: "v7.7.0",
			Address: "aws_ecs_service.this[0]",
			Inputs: []Input{
				// The inventory id is cluster/name.
				// The module input is the service name.
				{From: "id", To: "name", Type: TypeString, Convert: ConvertECSName},
				{From: "attribute:load_balancer_bindings", To: "load_balancer", Type: TypeMap, Convert: ConvertBindings},
				{From: "attribute:launch_type", To: "launch_type", Type: TypeString},
				{From: "attribute:desired_count", To: "desired_count", Type: TypeNumber, Convert: ConvertNumber},
				// The inventory value is ENABLED or DISABLED.
				// The module input is a bool.
				{From: "attribute:assign_public_ip", To: "assign_public_ip", Type: TypeBool, Convert: ConvertEnabled},
				// On import, the provider stores task_definition as family:revision, because the prior value is not an ARN.
				// The unit passes the same form, so the plan does not change task_definition.
				// Provider file internal/service/ecs/service.go, function resourceServiceRead.
				{From: "attribute:task_definition", To: "task_definition_arn", Type: TypeString, Convert: ConvertECSTaskRevision},
				// The attribute cluster is the cluster name.
				// The module input is the cluster ARN.
				{From: "attribute:cluster", To: "cluster_arn", Type: TypeString, Convert: ConvertECSCluster},
				{From: "link:uses:aws_subnet", To: "subnet_ids", Type: TypeList, Convert: ConvertLinkList},
				{From: "index:security_group", To: "security_group_ids", Type: TypeList, Convert: ConvertIndexList},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// create_task_definition defaults to true.
				// A true value creates a new task definition and ignores task_definition_arn.
				{To: "create_task_definition", Type: TypeBool, Literal: "false"},
				// The task execution role and the task role are created with the task definition.
				// A false value keeps the existing roles.
				{To: "create_task_exec_iam_role", Type: TypeBool, Literal: "false"},
				{To: "create_task_exec_policy", Type: TypeBool, Literal: "false"},
				{To: "create_tasks_iam_role", Type: TypeBool, Literal: "false"},
				// create_security_group defaults to true.
				// The existing security group IDs come from security_group_N.
				{To: "create_security_group", Type: TypeBool, Literal: "false"},
				// The module default of each of these inputs is not the AWS value.
				{From: "attribute:enable_ecs_managed_tags", To: "enable_ecs_managed_tags", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:deployment_minimum_healthy_percent", To: "deployment_minimum_healthy_percent", Type: TypeNumber, Convert: ConvertNumber},
				{From: "attribute:deployment_maximum_percent", To: "deployment_maximum_percent", Type: TypeNumber, Convert: ConvertNumber},
				// Each of these inputs creates a resource that is not part of the existing service.
				{To: "create_iam_role", Type: TypeBool, Literal: "false"},
				{To: "create_infrastructure_iam_role", Type: TypeBool, Literal: "false"},
				{To: "enable_autoscaling", Type: TypeBool, Literal: "false"},
				// The provider does not read force_new_deployment or wait_for_steady_state when it imports a service.
				// Each value is null after the import, and no unit value is null:
				// the module makes force_new_deployment not nullable, and the provider default of wait_for_steady_state is false.
				// Thus the plan updates each value from null to false.
				// An apply of that update calls UpdateService with the current settings of the service.
				// The module default true would also start a new deployment, so the unit uses false.
				// scripts/import-only.jq allows only this update.
				// Provider v6.75.0, file internal/service/ecs/service.go, functions resourceServiceImport and resourceServiceFlatten.
				{To: "force_new_deployment", Type: TypeBool, Literal: "false"},
			},
		},
		"aws_ecs_task_definition": {
			Address: "aws_ecs_task_definition.this",
			Inputs: []Input{
				{From: "attribute:family", To: "family"},
				{From: "attribute:container_definitions", To: "container_definitions"},
				{From: "attribute:network_mode", To: "network_mode"},
				{From: "attribute:cpu", To: "cpu"},
				{From: "attribute:memory", To: "memory"},
				{From: "attribute:execution_role_arn", To: "execution_role_arn"},
				{From: "attribute:task_role_arn", To: "task_role_arn"},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The ecs service module creates aws_ecs_task_definition.this[0] only together with a service. The container-definition module does not declare aws_ecs_task_definition. There is no module for one task definition.",
		},
		// aws_lb.this uses count.
		// The address is aws_lb.this[0] when the module creates the load balancer.
		// Tag v10.5.1, file main.tf.
		"aws_lb": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-alb.git",
			Version: "v10.5.1",
			Address: "aws_lb.this[0]",
			Inputs: []Input{
				{From: "id", To: "name", Type: TypeString},
				// The inventory scheme is a name.
				// The module input internal is a bool.
				{From: "attribute:scheme", To: "internal", Type: TypeBool, Convert: ConvertALBInternal},
				{From: "attribute:ip_address_type", To: "ip_address_type", Type: TypeString},
				{From: "attribute:type", To: "load_balancer_type", Type: TypeString},
				{From: "link:member_of:aws_vpc", To: "vpc_id", Type: TypeString},
				{From: "link:uses:aws_subnet", To: "subnets", Type: TypeList, Convert: ConvertLinkList},
				{From: "index:security_group", To: "security_groups", Type: TypeList, Convert: ConvertIndexList},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// The module sets enable_deletion_protection and drop_invalid_header_fields to true by default.
				// AWS sets both to false for a new load balancer.
				// The discovered values keep the import plan free of an update.
				// Tag v10.5.1, file variables.tf.
				{From: "attribute:deletion_protection", To: "enable_deletion_protection", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:drop_invalid_header_fields", To: "drop_invalid_header_fields", Type: TypeBool, Convert: ConvertBool},
				// create_security_group defaults to true.
				// A true value creates a new security group and adds it to the load balancer.
				// The existing security group IDs come from security_group_N.
				{To: "create_security_group", Type: TypeBool, Literal: "false"},
			},
		},
		"aws_lb_listener": {
			Address: "aws_lb_listener.this",
			Inputs: []Input{
				{From: "attribute:load_balancer_arn", To: "load_balancer_arn"},
				{From: "attribute:protocol", To: "protocol"},
				{From: "attribute:port", To: "port", Type: TypeNumber, Convert: ConvertNumber},
				{From: "attribute:ssl_policy", To: "ssl_policy"},
				{From: "attribute:certificate_arn", To: "certificate_arn"},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The alb module v10.5.1 creates aws_lb_listener.this with for_each. The key is chosen by the caller. There is no single address for one listener.",
		},
		"aws_lb_target_group": {
			Address: "aws_lb_target_group.this",
			Inputs: []Input{
				{From: "id", To: "name"},
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "attribute:protocol", To: "protocol"},
				{From: "attribute:port", To: "port", Type: TypeNumber, Convert: ConvertNumber},
				{From: "attribute:target_type", To: "target_type"},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
			},
			Reason: "The alb module v10.5.1 creates aws_lb_target_group.this with for_each. The key is chosen by the caller. There is no single address for one target group.",
		},
		// aws_db_instance.this uses count.
		// The address is aws_db_instance.this[0] when the module creates the instance.
		// Tag v7.2.2, file modules/db_instance/main.tf.
		"aws_db_instance": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_instance",
			Version: "v7.2.2",
			Address: "aws_db_instance.this[0]",
			Inputs: []Input{
				{From: "id", To: "identifier", Type: TypeString},
				{From: "attribute:class", To: "instance_class", Type: TypeString},
				{From: "attribute:engine", To: "engine", Type: TypeString},
				{From: "attribute:engine_version", To: "engine_version", Type: TypeString},
				{From: "attribute:master_username", To: "username", Type: TypeString},
				{From: "attribute:allocated_storage", To: "allocated_storage", Type: TypeNumber, Convert: ConvertNumber},
				{From: "attribute:backup_retention_period", To: "backup_retention_period", Type: TypeNumber, Convert: ConvertNumber},
				{From: "attribute:publicly_accessible", To: "publicly_accessible", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:storage_encrypted", To: "storage_encrypted", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:multi_az", To: "multi_az", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:deletion_protection", To: "deletion_protection", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:kms_key_id", To: "kms_key_id", Type: TypeString},
				{From: "attribute:availability_zone", To: "availability_zone", Type: TypeString},
				{From: "attribute:db_subnet_group", To: "db_subnet_group_name", Type: TypeString},
				{From: "index:security_group", To: "vpc_security_group_ids", Type: TypeList, Convert: ConvertIndexList},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// The module sets auto_minor_version_upgrade and copy_tags_to_snapshot to true by default.
				// AWS sets copy_tags_to_snapshot to false for a new instance.
				// The discovered values keep the import plan free of an update.
				// Tag v7.2.2, file modules/db_instance/variables.tf.
				{From: "attribute:auto_minor_version_upgrade", To: "auto_minor_version_upgrade", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:copy_tags_to_snapshot", To: "copy_tags_to_snapshot", Type: TypeBool, Convert: ConvertBool},
				{From: "attribute:iam_database_authentication_enabled", To: "iam_database_authentication_enabled", Type: TypeBool, Convert: ConvertBool},
				// manage_master_user_password defaults to true.
				// The provider does not read this value, so the import leaves it empty.
				// A true value plans a change to the master password.
				// The constant false makes the module pass null, so the existing password setting does not change.
				{To: "manage_master_user_password", Type: TypeBool, Literal: "false"},
				// skip_final_snapshot defaults to false.
				// The import sets skip_final_snapshot to true, because no API returns the value.
				// A false value plans an update and a new random_id for the snapshot name.
				// To keep a final snapshot, set skip_final_snapshot to false before a destroy.
				{To: "skip_final_snapshot", Type: TypeBool, Literal: "true"},
			},
		},
		// aws_db_subnet_group.this uses count.
		// The address is aws_db_subnet_group.this[0] when the module creates the group.
		// Tag v7.2.2, file modules/db_subnet_group/main.tf.
		"aws_db_subnet_group": {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_subnet_group",
			Version: "v7.2.2",
			Address: "aws_db_subnet_group.this[0]",
			Inputs: []Input{
				{From: "id", To: "name", Type: TypeString},
				{From: "attribute:description", To: "description", Type: TypeString},
				{From: "link:uses:aws_subnet", To: "subnet_ids", Type: TypeList, Convert: ConvertLinkList},
				{From: "region", To: "region", Type: TypeString},
				{From: "tags", To: "tags", Type: TypeMap, Convert: ConvertStringMap},
				// use_name_prefix defaults to true.
				// A true value turns the name into a prefix.
				// The constant false keeps the inventory name.
				{To: "use_name_prefix", Type: TypeBool, Literal: "false"},
			},
		},
	},
}
