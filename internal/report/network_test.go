package report

import (
	"testing"

	"github.com/itstoni0/swale/internal/inventory"
)

// TestOpenIngressEdges checks the edge cases of SWL-NET-006 and SWL-NET-007.
// Data that discovery did not read fails the check.
func TestOpenIngressEdges(t *testing.T) {
	type attrs = map[string]string
	entry := func(protocol, from, to, source string) attrs {
		a := attrs{"ingress_rule_count": "1", "ingress_1_protocol": protocol, "ingress_1_source": source}
		if from != "" {
			a["ingress_1_from_port"] = from
		}
		if to != "" {
			a["ingress_1_to_port"] = to
		}
		return a
	}
	tests := []struct {
		name string
		rule string
		a    attrs
		fail bool
	}{
		{"no count key", "SWL-NET-006", attrs{}, true},
		{"count is not a number", "SWL-NET-006", attrs{"ingress_rule_count": "many"}, true},
		{"negative count", "SWL-NET-007", attrs{"ingress_rule_count": "-1"}, true},
		{"no rule", "SWL-NET-006", attrs{"ingress_rule_count": "0"}, false},
		{"entry has no source", "SWL-NET-006", attrs{"ingress_rule_count": "1", "ingress_1_protocol": "tcp"}, true},
		{"all protocols from anywhere", "SWL-NET-006", entry("-1", "", "", "0.0.0.0/0"), true},
		{"all protocols from a private range", "SWL-NET-006", entry("-1", "", "", "10.0.0.0/8"), false},
		{"tcp number 6", "SWL-NET-006", entry("6", "3306", "3306", "::/0"), true},
		{"udp is not checked", "SWL-NET-006", entry("udp", "1433", "1433", "0.0.0.0/0"), false},
		{"tcp with no port", "SWL-NET-007", entry("tcp", "", "", "0.0.0.0/0"), true},
		{"tcp with no to port", "SWL-NET-007", entry("tcp", "80", "", "0.0.0.0/0"), true},
		{"range includes the port", "SWL-NET-007", entry("tcp", "3000", "4000", "0.0.0.0/0"), true},
		{"range below the port", "SWL-NET-006", entry("tcp", "1", "1432", "0.0.0.0/0"), false},
		{"Redshift port", "SWL-NET-006", entry("tcp", "5439", "5439", "0.0.0.0/0"), true},
		{"OpenSearch port", "SWL-NET-006", entry("tcp", "9200", "9200", "::/0"), true},
		{"Memcached port", "SWL-NET-006", entry("tcp", "11211", "11211", "0.0.0.0/0"), true},
		{"port between two database ports", "SWL-NET-006", entry("tcp", "9201", "11210", "0.0.0.0/0"), false},
		{"web port is not an admin port", "SWL-NET-007", entry("tcp", "443", "443", "::/0"), false},
		{"second entry fails", "SWL-NET-007", attrs{
			"ingress_rule_count": "2",
			"ingress_1_protocol": "tcp", "ingress_1_from_port": "22", "ingress_1_to_port": "22", "ingress_1_source": "10.0.0.0/8",
			"ingress_2_protocol": "tcp", "ingress_2_from_port": "3389", "ingress_2_to_port": "3389", "ingress_2_source": "0.0.0.0/0",
		}, true},
		{"other resource type", "SWL-NET-006", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{Type: "aws_security_group", ID: "sg", Attributes: tc.a}
			if tc.a == nil {
				r.Type = "aws_vpc"
			}
			if got := fails(tc.rule, r, nil); got != tc.fail {
				t.Fatalf("fails = %v, want %v", got, tc.fail)
			}
		})
	}
}

// TestDefaultGroupEdges checks the edge cases of SWL-NET-008.
func TestDefaultGroupEdges(t *testing.T) {
	type attrs = map[string]string
	tests := []struct {
		name string
		a    attrs
		fail bool
	}{
		{"other group with rules", attrs{"group_name": "web", "ingress_rule_count": "3", "egress_rule_count": "1"}, false},
		{"ingress rule", attrs{"group_name": "default", "ingress_rule_count": "1", "egress_rule_count": "0"}, true},
		{"no ingress count", attrs{"group_name": "default", "egress_rule_count": "0"}, true},
		{"no egress count", attrs{"group_name": "default", "ingress_rule_count": "0"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{Type: "aws_security_group", ID: "sg", Attributes: tc.a}
			if got := fails("SWL-NET-008", r, nil); got != tc.fail {
				t.Fatalf("fails = %v, want %v", got, tc.fail)
			}
		})
	}
}

// TestDatabaseSubnetEdges checks the edge cases of SWL-NET-009.
// The check finds the route table of the subnet, or the main table of its VPC.
func TestDatabaseSubnetEdges(t *testing.T) {
	type attrs = map[string]string
	usesSubnet := inventory.Link{Relation: "uses", TargetType: "aws_subnet", TargetID: "s"}
	inVPC := func(id string) inventory.Link {
		return inventory.Link{Relation: "member_of", TargetType: "aws_vpc", TargetID: id}
	}
	subnet := inventory.Resource{Type: "aws_subnet", ID: "s", Links: []inventory.Link{inVPC("v")}}
	group := inventory.Resource{Type: "aws_db_subnet_group", ID: "db", Links: []inventory.Link{usesSubnet}}
	table := func(a attrs, links ...inventory.Link) inventory.Resource {
		return inventory.Resource{Type: "aws_route_table", ID: "rtb", Attributes: a, Links: links}
	}
	private := attrs{"route_count": "1", "route_1_target": "local"}
	public := attrs{"route_count": "2", "route_1_target": "local", "route_2_target": "igw-1"}
	mainPublic := attrs{"main": "true", "route_count": "1", "route_1_target": "igw-1"}
	tests := []struct {
		name   string
		subnet inventory.Resource
		all    []inventory.Resource
		fail   bool
	}{
		{"not a database subnet", subnet, []inventory.Resource{table(public, usesSubnet)}, false},
		{"database instance link is not a subnet group", subnet, []inventory.Resource{{Type: "aws_db_instance", Links: []inventory.Link{usesSubnet}}, table(public, usesSubnet)}, false},
		{"explicit table with an internet route", subnet, []inventory.Resource{group, table(public, usesSubnet)}, true},
		{"explicit table wins over the main table", subnet, []inventory.Resource{group, table(mainPublic, inVPC("v")), table(private, usesSubnet, inVPC("v"))}, false},
		{"main table with an internet route", subnet, []inventory.Resource{group, table(mainPublic, inVPC("v"))}, true},
		{"main table of another VPC", subnet, []inventory.Resource{group, table(mainPublic, inVPC("other"))}, true},
		{"table of the VPC that is not main", subnet, []inventory.Resource{group, table(attrs{"main": "false", "route_count": "0"}, inVPC("v"))}, true},
		{"private main table", subnet, []inventory.Resource{group, table(attrs{"main": "true", "route_count": "0"}, inVPC("v"))}, false},
		{"no route table", subnet, []inventory.Resource{group}, true},
		{"subnet with no VPC link", inventory.Resource{Type: "aws_subnet", ID: "s"}, []inventory.Resource{group, table(attrs{"main": "true", "route_count": "0"}, inVPC("v"))}, true},
		{"no route count", subnet, []inventory.Resource{group, table(attrs{"route_1_target": "local"}, usesSubnet)}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := fails("SWL-NET-009", tc.subnet, tc.all); got != tc.fail {
				t.Fatalf("fails = %v, want %v", got, tc.fail)
			}
		})
	}
}

// TestVPCSettingEdges checks the edge cases of SWL-NET-010 and SWL-NET-011.
func TestVPCSettingEdges(t *testing.T) {
	type attrs = map[string]string
	tests := []struct {
		name string
		rule string
		a    attrs
		fail bool
	}{
		{"DNS support off", "SWL-NET-010", attrs{"enable_dns_hostnames": "true", "enable_dns_support": "false"}, true},
		{"DNS keys absent", "SWL-NET-010", attrs{}, true},
		{"no flow log count", "SWL-NET-011", attrs{"flow_log_1_status": "ACTIVE"}, true},
		{"flow log not active", "SWL-NET-011", attrs{"flow_log_count": "1", "flow_log_1_status": "INACTIVE"}, true},
		{"second flow log active", "SWL-NET-011", attrs{"flow_log_count": "2", "flow_log_1_status": "INACTIVE", "flow_log_2_status": "ACTIVE"}, false},
		{"active entry past the count", "SWL-NET-011", attrs{"flow_log_count": "1", "flow_log_2_status": "ACTIVE"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{Type: "aws_vpc", ID: "v", Attributes: tc.a}
			if got := fails(tc.rule, r, nil); got != tc.fail {
				t.Fatalf("fails = %v, want %v", got, tc.fail)
			}
		})
	}
}
