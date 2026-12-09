package generate_test

import (
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/rds"
	"github.com/itstoni0/swale/internal/inventory"
)

// The vpc module v6.9.0 merges { Name = var.name } into the VPC tags, and var.name is empty by default.
// A VPC with no Name tag then plans a new empty Name tag.
// A null Name value removes the key from the merged map, so the plan does not add a tag.
// Tag v6.9.0, file main.tf, resource aws_vpc.this.
func TestVPCTagsWithoutNameSetNameToNull(t *testing.T) {
	tests := []struct {
		name string
		tags map[string]string
		want []string
	}{
		{
			name: "no tags",
			tags: nil,
			want: []string{"tags = { Name = null }"},
		},
		{
			name: "other tags",
			tags: map[string]string{"env": "prod"},
			want: []string{"Name = null", `env = "prod"`},
		},
		{
			name: "sorted keys",
			tags: map[string]string{"Cost": "a", "env": "prod"},
			want: []string{`{ Cost = "a", Name = null, env = "prod" }`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := moduleDefaultResource(network.TypeVPC)
			res.Tags = tc.tags
			text := writeOne(t, res)
			flat := strings.Join(strings.Fields(text), " ")
			for _, want := range tc.want {
				if !strings.Contains(flat, want) {
					t.Fatalf("unit does not contain %q\n%s", want, text)
				}
			}
		})
	}
}

// TestVPCTagsKeepDiscoveredName checks a VPC with a Name tag.
// The tag value wins over var.name in the module merge, so the unit keeps the value and adds no null.
func TestVPCTagsKeepDiscoveredName(t *testing.T) {
	for _, value := range []string{"app", ""} {
		res := moduleDefaultResource(network.TypeVPC)
		res.Tags = map[string]string{"Name": value, "env": "prod"}
		text := writeOne(t, res)
		flat := strings.Join(strings.Fields(text), " ")
		if !strings.Contains(flat, `Name = "`+value+`"`) || strings.Contains(flat, "null") {
			t.Fatalf("Name %q: unit\n%s", value, text)
		}
	}
}

// TestNameNullOnlyForVPC checks that other resource types keep the plain tag map.
// A resource with no tags gets no tags input.
func TestNameNullOnlyForVPC(t *testing.T) {
	for _, resourceType := range []string{network.TypeSubnet, rds.TypeDBInstance} {
		res := moduleDefaultResource(resourceType)
		res.Tags = map[string]string{"env": "prod"}
		if text := writeOne(t, res); strings.Contains(text, "null") {
			t.Fatalf("%s: unit\n%s", resourceType, text)
		}
		if text := writeOne(t, moduleDefaultResource(resourceType)); strings.Contains(text, "tags") {
			t.Fatalf("%s: unit with no tags\n%s", resourceType, text)
		}
	}
}

// TestVPCUnitLeavesFlowLogsOut checks that the VPC unit does not turn on a module flow log.
// The module creates a new flow log, a log group, and an IAM role, and it does not import an existing flow log.
// The report lists the discovered flow logs as unmapped.
func TestVPCUnitLeavesFlowLogsOut(t *testing.T) {
	res := moduleDefaultResource(network.TypeVPC)
	res.Attributes["flow_log_count"] = "1"
	res.Attributes["flow_log_1_id"] = "fl-0abc4444"
	res.Attributes["flow_log_1_destination_type"] = "cloud-watch-logs"
	if text := writeOne(t, res); strings.Contains(text, "flow_log") {
		t.Fatalf("unit sets a flow log input\n%s", text)
	}
	report := writeOK(t, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
	var names []string
	for _, item := range report.Unmapped {
		names = append(names, item.Name)
	}
	if strings.Join(names, ",") != "flow_log_1_destination_type,flow_log_1_id" {
		t.Fatalf("unmapped = %#v", report.Unmapped)
	}
}
