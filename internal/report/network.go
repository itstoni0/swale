package report

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/itstoni0/swale/internal/inventory"
)

// databasePorts are the ports of SWL-NET-006.
// The ports are SQL Server, Oracle, MySQL, PostgreSQL, Redshift, Redis, OpenSearch, Memcached, and MongoDB.
var databasePorts = []int{1433, 1521, 3306, 5432, 5439, 6379, 9200, 11211, 27017}

// adminPorts are the ports of SWL-NET-007.
// The ports are SSH and the Remote Desktop Protocol.
var adminPorts = []int{22, 3389}

// count returns the value of a count key.
// The bool is false when the key is absent or is not a whole number.
// A false bool means that discovery did not read the list.
func count(a map[string]string, key string) (int, bool) {
	n, err := strconv.Atoi(a[key])
	return n, err == nil && n >= 0
}

// openIngress reports whether an ingress entry from any address includes one of the ports.
// It also reports true when the rule data is absent or not complete.
func openIngress(a map[string]string, ports []int) bool {
	n, ok := count(a, "ingress_rule_count")
	if !ok {
		return true
	}
	for i := 1; i <= n; i++ {
		key := fmt.Sprintf("ingress_%d_", i)
		source, found := a[key+"source"]
		if !found {
			return true
		}
		if source != "0.0.0.0/0" && source != "::/0" {
			continue
		}
		switch a[key+"protocol"] {
		case "-1":
			return true
		case "tcp", "6":
		default:
			continue
		}
		// An entry with no port, or with a port that is not a number, includes all ports.
		from, fromErr := strconv.Atoi(a[key+"from_port"])
		to, toErr := strconv.Atoi(a[key+"to_port"])
		if fromErr != nil || toErr != nil {
			return true
		}
		for _, port := range ports {
			if from <= port && port <= to {
				return true
			}
		}
	}
	return false
}

// defaultGroupOpen reports whether a default security group has a rule.
// It also reports true when a count key is absent.
func defaultGroupOpen(a map[string]string) bool {
	if a["group_name"] != "default" {
		return false
	}
	return a["ingress_rule_count"] != "0" || a["egress_rule_count"] != "0"
}

// databaseSubnetPublic reports whether a database subnet has a route to an internet gateway.
// A database subnet is a subnet that a DB subnet group uses.
// It also reports true when the route table or its route count is absent.
func databaseSubnetPublic(subnet inventory.Resource, all []inventory.Resource) bool {
	if !slices.ContainsFunc(all, func(r inventory.Resource) bool {
		return r.Type == "aws_db_subnet_group" && slices.Contains(linked(r, "uses", "aws_subnet"), subnet.ID)
	}) {
		return false
	}
	table, ok := subnetRouteTable(subnet, all)
	if !ok {
		return true
	}
	n, ok := count(table.Attributes, "route_count")
	if !ok {
		return true
	}
	for i := 1; i <= n; i++ {
		if strings.HasPrefix(table.Attributes[fmt.Sprintf("route_%d_target", i)], "igw-") {
			return true
		}
	}
	return false
}

// subnetRouteTable returns the route table that uses the subnet.
// When no table uses the subnet, it returns the main table of the subnet VPC.
func subnetRouteTable(subnet inventory.Resource, all []inventory.Resource) (inventory.Resource, bool) {
	for _, r := range all {
		if r.Type == "aws_route_table" && slices.Contains(linked(r, "uses", "aws_subnet"), subnet.ID) {
			return r, true
		}
	}
	vpcs := linked(subnet, "member_of", "aws_vpc")
	for _, r := range all {
		if r.Type != "aws_route_table" || r.Attributes["main"] != "true" {
			continue
		}
		if slices.ContainsFunc(linked(r, "member_of", "aws_vpc"), func(id string) bool { return slices.Contains(vpcs, id) }) {
			return r, true
		}
	}
	return inventory.Resource{}, false
}

// activeFlowLog reports whether a flow log up to the count is ACTIVE.
// It reports false when the count key is absent.
func activeFlowLog(a map[string]string) bool {
	n, ok := count(a, "flow_log_count")
	if !ok {
		return false
	}
	for i := 1; i <= n; i++ {
		if a[fmt.Sprintf("flow_log_%d_status", i)] == "ACTIVE" {
			return true
		}
	}
	return false
}
