package generate_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/rds"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
)

// moduleDefault is one module input whose module default is not the AWS value of an existing resource.
// A unit that does not set the input plans an update after the import.
type moduleDefault struct {
	resourceType string
	// attribute is the inventory attribute.
	// attribute is empty for a constant input.
	attribute string
	input     string
	// constant is the HCL value of a constant input.
	constant string
	// values maps each discovered value to the HCL value of the input.
	// A nil map means the discovered values true and false, which the unit copies.
	values map[string]string
	// bad is a discovered value that does not convert.
	// An empty bad means "yes".
	bad string
}

// moduleDefaults lists each input of this kind in the public catalog.
// Each case is a module default that differs from the value that the import reads.
var moduleDefaults = []moduleDefault{
	// The alb module v10.5.1 sets enable_deletion_protection to true.
	{resourceType: alb.TypeLoadBalancer, attribute: "deletion_protection", input: "enable_deletion_protection"},
	// The alb module v10.5.1 sets drop_invalid_header_fields to true.
	{resourceType: alb.TypeLoadBalancer, attribute: "drop_invalid_header_fields", input: "drop_invalid_header_fields"},
	// The alb module v10.5.1 creates a security group and adds it to the load balancer.
	{resourceType: alb.TypeLoadBalancer, input: "create_security_group", constant: "false"},
	// The rds db_instance module v7.2.2 sets auto_minor_version_upgrade to true.
	{resourceType: rds.TypeDBInstance, attribute: "auto_minor_version_upgrade", input: "auto_minor_version_upgrade"},
	// The rds db_instance module v7.2.2 sets copy_tags_to_snapshot to true.
	{resourceType: rds.TypeDBInstance, attribute: "copy_tags_to_snapshot", input: "copy_tags_to_snapshot"},
	// The module and AWS both set iam_database_authentication_enabled to false.
	// Discovery reads the value, so a resource with true must keep true.
	{resourceType: rds.TypeDBInstance, attribute: "iam_database_authentication_enabled", input: "iam_database_authentication_enabled"},
	// The provider does not read manage_master_user_password.
	// The module default true plans a change to the master password.
	{resourceType: rds.TypeDBInstance, input: "manage_master_user_password", constant: "false"},
	// The import sets skip_final_snapshot to true.
	// The module default false plans an update and a new random_id.
	{resourceType: rds.TypeDBInstance, input: "skip_final_snapshot", constant: "true"},
	// The security-group module v6.0.0 sets enable_exclusive_rules to true.
	// The module then creates aws_vpc_security_group_rules_exclusive with only the module rules.
	// The unit gives no rules, so an apply removes each existing rule of the group.
	// The constant false keeps the existing rules out of the unit.
	{resourceType: network.TypeSecurityGroup, input: "enable_exclusive_rules", constant: "false"},
	// The import cannot read skip_destroy for the public access block.
	// The s3-bucket module v5.18.0 sets skip_destroy_public_access_block to true, so the plan shows an update.
	{resourceType: s3.TypeBucket, input: "skip_destroy_public_access_block", constant: "false"},
	// The vpc module v6.9.0 adopts the default security group, network ACL, and route table of the VPC.
	// The module then removes their rules, routes, and tags.
	{resourceType: network.TypeVPC, input: "manage_default_security_group", constant: "false"},
	{resourceType: network.TypeVPC, input: "manage_default_network_acl", constant: "false"},
	{resourceType: network.TypeVPC, input: "manage_default_route_table", constant: "false"},
	// The ecs cluster module v7.7.0 creates a log group, an IAM policy, an IAM role, an instance profile, and a security group.
	// None of these resources is part of an existing cluster.
	{resourceType: ecs.TypeCluster, input: "create_cloudwatch_log_group", constant: "false"},
	{resourceType: ecs.TypeCluster, input: "create_task_exec_policy", constant: "false"},
	{resourceType: ecs.TypeCluster, input: "create_infrastructure_iam_role", constant: "false"},
	{resourceType: ecs.TypeCluster, input: "create_node_iam_instance_profile", constant: "false"},
	{resourceType: ecs.TypeCluster, input: "create_security_group", constant: "false"},
	// The ecs cluster module v7.7.0 turns on Container Insights.
	{resourceType: ecs.TypeCluster, attribute: "container_insights", input: "setting", values: map[string]string{
		"disabled": `[{ name = "containerInsights", value = "disabled" }]`,
		"enabled":  `[{ name = "containerInsights", value = "enabled" }]`,
		"enhanced": `[{ name = "containerInsights", value = "enhanced" }]`,
	}},
	// The ecs cluster module v7.7.0 sets an execute command log configuration with a placeholder log group.
	// A cluster with no configuration needs null.
	{resourceType: ecs.TypeCluster, attribute: "configuration", input: "configuration", values: map[string]string{
		`{}`: `null`,
		`{"execute_command_configuration":{"logging":"DEFAULT"}}`: `{ execute_command_configuration = { logging = "DEFAULT" } }`,
		`{"execute_command_configuration":{"kms_key_id":"key-1","log_configuration":{"cloud_watch_encryption_enabled":true,"cloud_watch_log_group_name":"exec","s3_bucket_encryption_enabled":false,"s3_bucket_name":"logs","s3_key_prefix":"exec/"},"logging":"OVERRIDE"},"managed_storage_configuration":{"fargate_ephemeral_storage_kms_key_id":"key-2","kms_key_id":"key-3"}}`: `{ execute_command_configuration = { kms_key_id = "key-1" log_configuration = { cloud_watch_encryption_enabled = true, cloud_watch_log_group_name = "exec", s3_bucket_encryption_enabled = false, s3_bucket_name = "logs", s3_key_prefix = "exec/" } logging = "OVERRIDE" } managed_storage_configuration = { fargate_ephemeral_storage_kms_key_id = "key-2", kms_key_id = "key-3" } }`,
	}},
	// The ecs cluster module v7.7.0 always creates aws_ecs_cluster_capacity_providers.
	// The unit imports it, so the unit needs the discovered providers and strategy.
	{resourceType: ecs.TypeCluster, attribute: "default_capacity_provider_strategy", input: "default_capacity_provider_strategy", values: map[string]string{
		`[]`: `{}`,
		`[{"capacity_provider":"FARGATE","weight":1,"base":2},{"capacity_provider":"FARGATE_SPOT","weight":3,"base":0}]`: `{ FARGATE = { base = 2, weight = 1 } FARGATE_SPOT = { base = 0, weight = 3 } }`,
	}},
	{resourceType: ecs.TypeCluster, attribute: "capacity_provider_1", input: "cluster_capacity_providers", values: map[string]string{
		"FARGATE": `["FARGATE"]`,
	}, bad: inventory.Redacted},
	// The ecs service module v7.7.0 creates an IAM role, an autoscaling target, and an infrastructure IAM role.
	// None of these resources is part of an existing service.
	{resourceType: ecs.TypeService, input: "create_iam_role", constant: "false"},
	{resourceType: ecs.TypeService, input: "enable_autoscaling", constant: "false"},
	{resourceType: ecs.TypeService, input: "create_infrastructure_iam_role", constant: "false"},
	// On import, the provider stores task_definition as family:revision, because the prior value is not an ARN.
	// An ARN in the unit plans an update after the import.
	{resourceType: ecs.TypeService, attribute: "task_definition", input: "task_definition_arn", values: map[string]string{
		"arn:aws:ecs:us-east-1:111122223333:task-definition/web-app_1:12":     `"web-app_1:12"`,
		"arn:aws-us-gov:ecs:us-gov-west-1:111122223333:task-definition/web:3": `"web:3"`,
		"web:3": `"web:3"`,
	}},
	// The provider does not read force_new_deployment on import.
	// With false, the roundtrip plan of the service shows only the import.
	// With the module default true, each later update starts a new deployment.
	{resourceType: ecs.TypeService, input: "force_new_deployment", constant: "false"},
	// The ecs service module v7.7.0 sets enable_ecs_managed_tags to true. AWS uses false.
	{resourceType: ecs.TypeService, attribute: "enable_ecs_managed_tags", input: "enable_ecs_managed_tags"},
	// The ecs service module v7.7.0 sets deployment_minimum_healthy_percent to 66. AWS uses 100.
	{resourceType: ecs.TypeService, attribute: "deployment_minimum_healthy_percent", input: "deployment_minimum_healthy_percent", values: map[string]string{
		"0": "0", "50": "50", "100": "100",
	}},
	// The module and AWS both use 200. Discovery reads the value, so a service with another value keeps it.
	{resourceType: ecs.TypeService, attribute: "deployment_maximum_percent", input: "deployment_maximum_percent", values: map[string]string{
		"150": "150", "200": "200",
	}},
}

// TestModuleDefaultsUseDiscoveredValues checks each input in moduleDefaults.
// The test fails when a catalog entry drops one of these inputs.
// Each discovered setting is checked with true and with false.
func TestModuleDefaultsUseDiscoveredValues(t *testing.T) {
	for _, tc := range moduleDefaults {
		values := tc.values
		switch {
		case tc.attribute == "":
			values = map[string]string{"": tc.constant}
		case values == nil:
			values = map[string]string{"true": "true", "false": "false"}
		}
		for value, want := range values {
			t.Run(tc.resourceType+"/"+tc.input+"="+value, func(t *testing.T) {
				res := moduleDefaultResource(tc.resourceType)
				if tc.attribute != "" {
					res.Attributes[tc.attribute] = value
				}
				text := writeOne(t, res)
				if !hasAssign(text, tc.input, want) {
					t.Fatalf("unit does not set %s = %s\n%s", tc.input, want, text)
				}
			})
		}
	}
}

// TestModuleDefaultsSkipMissingValues checks a resource with no discovered value.
// The unit does not guess the value.
// The constant inputs stay in the unit.
func TestModuleDefaultsSkipMissingValues(t *testing.T) {
	for _, resourceType := range moduleDefaultTypes() {
		text := writeOne(t, moduleDefaultResource(resourceType))
		for _, tc := range moduleDefaults {
			if tc.resourceType != resourceType {
				continue
			}
			assigned := strings.Contains(strings.Join(strings.Fields(text), " "), tc.input+" = ")
			if tc.attribute == "" && !assigned {
				t.Fatalf("%s: constant %s is missing\n%s", resourceType, tc.input, text)
			}
			if tc.attribute != "" && assigned {
				t.Fatalf("%s: %s is set with no discovered value\n%s", resourceType, tc.input, text)
			}
		}
	}
}

// TestModuleDefaultsRefuseBadValues checks a discovered value that is not true or false.
func TestModuleDefaultsRefuseBadValues(t *testing.T) {
	for _, tc := range moduleDefaults {
		if tc.attribute == "" {
			continue
		}
		bad := tc.bad
		if bad == "" {
			bad = "yes"
		}
		res := moduleDefaultResource(tc.resourceType)
		res.Attributes[tc.attribute] = bad
		_, err := generate.Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
		if !errors.Is(err, generate.ErrConvert) {
			t.Fatalf("%s %s: err = %v, want ErrConvert", tc.resourceType, tc.attribute, err)
		}
	}
}

// moduleDefaultTypes returns each resource type in moduleDefaults once, in table order.
func moduleDefaultTypes() []string {
	var types []string
	for _, tc := range moduleDefaults {
		if !slices.Contains(types, tc.resourceType) {
			types = append(types, tc.resourceType)
		}
	}
	return types
}

func moduleDefaultResource(resourceType string) inventory.Resource {
	id := "demo"
	if resourceType == ecs.TypeService {
		id = "demo/app"
	}
	res := resource(resourceType, id, inventory.StatusUnmanaged, map[string]string{}, nil)
	if resourceType == alb.TypeLoadBalancer {
		res.ARN = "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/demo/aabbccddeeff0011"
	}
	return res
}

func writeOne(t *testing.T, res inventory.Resource) string {
	t.Helper()
	dir := t.TempDir()
	report, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	// The other file is providers.tf.
	if len(report.Files) != 2 {
		t.Fatalf("files = %#v", report.Files)
	}
	return readOut(t, dir, report.Files[0])
}
