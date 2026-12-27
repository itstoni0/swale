package generate_test

import (
	"errors"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
)

// TestECSClusterValuesRender checks cluster values that the module defaults test does not cover.
func TestECSClusterValuesRender(t *testing.T) {
	tests := []struct {
		name      string
		attribute string
		value     string
		input     string
		want      string
	}{
		{
			name:      "empty execute command configuration",
			attribute: "configuration",
			value:     `{"execute_command_configuration":{}}`,
			input:     "configuration",
			want:      `{ execute_command_configuration = {} }`,
		},
		{
			name:      "log configuration with no values",
			attribute: "configuration",
			value:     `{"execute_command_configuration":{"log_configuration":{}}}`,
			input:     "configuration",
			want:      `{ execute_command_configuration = { log_configuration = {} } }`,
		},
		{
			name:      "managed storage only",
			attribute: "configuration",
			value:     `{"managed_storage_configuration":{"kms_key_id":"key-\"1\""}}`,
			input:     "configuration",
			want:      `{ managed_storage_configuration = { kms_key_id = "key-\"1\"" } }`,
		},
		{
			name:      "strategy with a quoted key",
			attribute: "default_capacity_provider_strategy",
			value:     `[{"capacity_provider":"my-provider","weight":0,"base":0}]`,
			input:     "default_capacity_provider_strategy",
			want:      `{ "my-provider" = { base = 0, weight = 0 } }`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			res := moduleDefaultResource(ecs.TypeCluster)
			res.Attributes[test.attribute] = test.value
			text := writeOne(t, res)
			if !hasAssign(text, test.input, test.want) {
				t.Fatalf("unit does not set %s = %s\n%s", test.input, test.want, text)
			}
		})
	}
}

// TestECSClusterValuesRefuseBadText checks each cluster value that does not convert.
// The unit does not guess a value from bad text.
func TestECSClusterValuesRefuseBadText(t *testing.T) {
	tests := []struct {
		name      string
		attribute string
		value     string
	}{
		{name: "redacted insights", attribute: "container_insights", value: inventory.Redacted},
		{name: "upper case insights", attribute: "container_insights", value: "ENABLED"},
		{name: "redacted configuration", attribute: "configuration", value: inventory.Redacted},
		{name: "configuration array", attribute: "configuration", value: `[]`},
		{name: "configuration null", attribute: "configuration", value: `null`},
		{name: "configuration unknown field", attribute: "configuration", value: `{"other":{}}`},
		{name: "configuration nested unknown field", attribute: "configuration", value: `{"execute_command_configuration":{"log_configuration":{"other":true}}}`},
		{name: "configuration wrong type", attribute: "configuration", value: `{"execute_command_configuration":{"logging":1}}`},
		{name: "configuration trailing text", attribute: "configuration", value: `{} {}`},
		{name: "configuration bad logging", attribute: "configuration", value: `{"execute_command_configuration":{"logging":"ALL"}}`},
		{name: "redacted strategy", attribute: "default_capacity_provider_strategy", value: inventory.Redacted},
		{name: "strategy object", attribute: "default_capacity_provider_strategy", value: `{}`},
		{name: "strategy null", attribute: "default_capacity_provider_strategy", value: `null`},
		{name: "strategy trailing text", attribute: "default_capacity_provider_strategy", value: `[] []`},
		{name: "strategy unknown field", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":1,"base":0,"other":1}]`},
		{name: "strategy no provider", attribute: "default_capacity_provider_strategy", value: `[{"weight":1,"base":0}]`},
		{name: "strategy blank provider", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":" ","weight":1,"base":0}]`},
		{name: "strategy duplicate provider", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":1,"base":0},{"capacity_provider":"FARGATE","weight":2,"base":0}]`},
		{name: "strategy negative weight", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":-1,"base":0}]`},
		{name: "strategy large weight", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":1001,"base":0}]`},
		{name: "strategy negative base", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":1,"base":-1}]`},
		{name: "strategy large base", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":1,"base":100001}]`},
		{name: "strategy no weight", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","base":0}]`},
		{name: "strategy no base", attribute: "default_capacity_provider_strategy", value: `[{"capacity_provider":"FARGATE","weight":1}]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			res := moduleDefaultResource(ecs.TypeCluster)
			res.Attributes[test.attribute] = test.value
			_, err := generate.Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
			if !errors.Is(err, generate.ErrConvert) {
				t.Fatalf("err = %v, want ErrConvert", err)
			}
		})
	}
}

// TestClusterImportsCapacityProviders checks the child that the cluster unit always imports.
// The child import ID is the cluster import ID.
func TestClusterImportsCapacityProviders(t *testing.T) {
	text := writeOne(t, moduleDefaultResource(ecs.TypeCluster))
	for _, address := range []string{"aws_ecs_cluster.this[0]", "aws_ecs_cluster_capacity_providers.this[0]"} {
		if !hasAssign(text, "to", "module.ecs_cluster-demo."+address+" id = \"demo\"") {
			t.Fatalf("unit does not import %s with id demo\n%s", address, text)
		}
	}
}

// TestECSTaskRevisionRefusesBadText checks each task definition value that does not convert.
func TestECSTaskRevisionRefusesBadText(t *testing.T) {
	for _, value := range []string{
		inventory.Redacted,
		"web",
		"web:",
		"web:0x1",
		"arn:aws:ecs:us-east-1:111122223333:service/web/app",
		"arn:aws:ecs:us-east-1:111122223333:task-definition/web",
		"arn:aws:ecs:us-east-1:111122223333:task-definition/web:1:2",
	} {
		t.Run(value, func(t *testing.T) {
			res := moduleDefaultResource(ecs.TypeService)
			res.Attributes["task_definition"] = value
			_, err := generate.Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
			if !errors.Is(err, generate.ErrConvert) {
				t.Fatalf("err = %v, want ErrConvert", err)
			}
		})
	}
}
