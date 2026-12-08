//go:build emulator

package network

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

// TestEmulatorDiscoversNetwork creates a small network with the AWS CLI.
// The test then reads that network.
// The network has a DNS setting, a flow log, a route, and a security group rule.
// The account is the emulator account 000000000000.
func TestEmulatorDiscoversNetwork(t *testing.T) {
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	if endpoint == "" {
		t.Fatal("AWS_ENDPOINT_URL is empty")
	}
	region := os.Getenv("AWS_REGION")
	if region == "" {
		t.Fatal("AWS_REGION is empty")
	}
	if os.Getenv("AWS_CA_BUNDLE") == "" {
		t.Fatal("AWS_CA_BUNDLE is empty")
	}
	t.Setenv("AWS_PAGER", "")

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	octet := 20 + int(time.Now().UnixNano()%200)
	vpcCIDR := fmt.Sprintf("10.%d.0.0/16", octet)
	subnetCIDR := fmt.Sprintf("10.%d.1.0/24", octet)
	sgName := fmt.Sprintf("swale-%d", time.Now().UnixNano())

	az := firstZone(t, ctx, region)
	vpcID := awsText(t, ctx, "ec2", "create-vpc", "--cidr-block", vpcCIDR, "--tag-specifications", "ResourceType=vpc,Tags=[{Key=Name,Value=swale-vpc}]", "--query", "Vpc.VpcId", "--output", "text")
	subnetID := awsText(t, ctx, "ec2", "create-subnet", "--vpc-id", vpcID, "--cidr-block", subnetCIDR, "--availability-zone", az, "--query", "Subnet.SubnetId", "--output", "text")
	routeTableID := awsText(t, ctx, "ec2", "create-route-table", "--vpc-id", vpcID, "--query", "RouteTable.RouteTableId", "--output", "text")
	gatewayID := awsText(t, ctx, "ec2", "create-internet-gateway", "--query", "InternetGateway.InternetGatewayId", "--output", "text")
	awsOK(t, ctx, "ec2", "attach-internet-gateway", "--internet-gateway-id", gatewayID, "--vpc-id", vpcID)
	allocationID := awsText(t, ctx, "ec2", "allocate-address", "--domain", "vpc", "--query", "AllocationId", "--output", "text")
	natID := awsText(t, ctx, "ec2", "create-nat-gateway", "--subnet-id", subnetID, "--allocation-id", allocationID, "--query", "NatGateway.NatGatewayId", "--output", "text")
	groupID := awsText(t, ctx, "ec2", "create-security-group", "--vpc-id", vpcID, "--group-name", sgName, "--description", "swale network discovery", "--query", "GroupId", "--output", "text")
	awsOK(t, ctx, "ec2", "modify-vpc-attribute", "--vpc-id", vpcID, "--enable-dns-hostnames", `{"Value":true}`)
	awsOK(t, ctx, "ec2", "create-route", "--route-table-id", routeTableID, "--destination-cidr-block", "0.0.0.0/0", "--gateway-id", gatewayID)
	awsOK(t, ctx, "ec2", "authorize-security-group-ingress", "--group-id", groupID, "--protocol", "tcp", "--port", "22", "--cidr", "0.0.0.0/0")
	bucket := fmt.Sprintf("swale-flow-logs-%d", time.Now().UnixNano())
	awsOK(t, ctx, "s3api", "create-bucket", "--bucket", bucket)
	flowLogID := awsText(t, ctx, "ec2", "create-flow-logs", "--resource-type", "VPC", "--resource-ids", vpcID, "--traffic-type", "REJECT", "--log-destination-type", "s3", "--log-destination", "arn:aws:s3:::"+bucket, "--query", "FlowLogIds[0]", "--output", "text")

	sess, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	got, err := Discover(ctx, sess)
	if err != nil {
		t.Fatalf("Discover: unexpected error: %v", err)
	}

	vpc := mustResource(t, got, vpcID, TypeVPC)
	if vpc.Account != "000000000000" {
		t.Fatalf("account %q, want %q", vpc.Account, "000000000000")
	}
	if vpc.Region != region {
		t.Fatalf("region %q, want %q", vpc.Region, region)
	}
	if vpc.Managed != inventory.StatusUnknown {
		t.Fatalf("managed status %q, want %q", vpc.Managed, inventory.StatusUnknown)
	}
	if vpc.ARN == "" {
		t.Fatal("VPC ARN is empty")
	}
	if vpc.Tags["Name"] != "swale-vpc" {
		t.Fatalf("VPC Name tag %q, want %q", vpc.Tags["Name"], "swale-vpc")
	}
	wantAttributes(t, vpc, map[string]string{
		"enable_dns_hostnames":    "true",
		"enable_dns_support":      "true",
		"flow_log_count":          "1",
		"flow_log_1_id":           flowLogID,
		"flow_log_1_traffic_type": "REJECT",
	})

	subnet := mustResource(t, got, subnetID, TypeSubnet)
	if !hasLink(subnet, RelationMemberOf, TypeVPC, vpcID) {
		t.Fatalf("subnet %s has no link to VPC %s: %#v", subnetID, vpcID, subnet.Links)
	}
	group := mustResource(t, got, groupID, TypeSecurityGroup)
	if !hasLink(group, RelationMemberOf, TypeVPC, vpcID) {
		t.Fatalf("security group %s has no link to VPC %s: %#v", groupID, vpcID, group.Links)
	}
	wantAttributes(t, group, map[string]string{
		"ingress_rule_count":   "1",
		"ingress_1_protocol":   "tcp",
		"ingress_1_from_port":  "22",
		"ingress_1_to_port":    "22",
		"ingress_1_source":     "0.0.0.0/0",
		"egress_rule_count":    "1",
		"egress_1_protocol":    "-1",
		"egress_1_destination": "0.0.0.0/0",
	})
	routeTable := mustResource(t, got, routeTableID, TypeRouteTable)
	if !hasLink(routeTable, RelationMemberOf, TypeVPC, vpcID) {
		t.Fatalf("route table %s has no link to VPC %s: %#v", routeTableID, vpcID, routeTable.Links)
	}
	if !hasRoute(routeTable, "0.0.0.0/0", gatewayID) {
		t.Fatalf("route table %s has no route to %s: %#v", routeTableID, gatewayID, routeTable.Attributes)
	}
	gateway := mustResource(t, got, gatewayID, TypeInternetGateway)
	if !hasLink(gateway, RelationMemberOf, TypeVPC, vpcID) {
		t.Fatalf("internet gateway %s has no link to VPC %s: %#v", gatewayID, vpcID, gateway.Links)
	}
	natGateway := mustResource(t, got, natID, TypeNATGateway)
	if !hasLink(natGateway, RelationMemberOf, TypeVPC, vpcID) {
		t.Fatalf("NAT gateway %s has no link to VPC %s: %#v", natID, vpcID, natGateway.Links)
	}
	if !hasLink(natGateway, RelationUses, TypeSubnet, subnetID) {
		t.Fatalf("NAT gateway %s has no link to subnet %s: %#v", natID, subnetID, natGateway.Links)
	}

	for _, id := range []string{vpcID, subnetID, routeTableID, gatewayID, natID, groupID} {
		res, ok := resourceByID(got, id)
		if !ok {
			t.Fatalf("resource %s is missing", id)
		}
		if res.ARN == "" {
			t.Fatalf("resource %s ARN is empty", id)
		}
		if res.Managed != inventory.StatusUnknown {
			t.Fatalf("resource %s managed status %q", id, res.Managed)
		}
	}

	still := awsText(t, ctx, "ec2", "describe-vpcs", "--vpc-ids", vpcID, "--query", "Vpcs[0].VpcId", "--output", "text")
	if still != vpcID {
		t.Fatalf("VPC %s is missing after discovery", vpcID)
	}
	still = awsText(t, ctx, "ec2", "describe-subnets", "--subnet-ids", subnetID, "--query", "Subnets[0].SubnetId", "--output", "text")
	if still != subnetID {
		t.Fatalf("subnet %s is missing after discovery", subnetID)
	}
	still = awsText(t, ctx, "ec2", "describe-security-groups", "--group-ids", groupID, "--query", "SecurityGroups[0].GroupId", "--output", "text")
	if still != groupID {
		t.Fatalf("security group %s is missing after discovery", groupID)
	}
}

// wantAttributes fails when a key does not have the wanted value.
// The resource can have other keys.
func wantAttributes(t *testing.T, res inventory.Resource, want map[string]string) {
	t.Helper()
	for key, value := range want {
		if got := res.Attributes[key]; got != value {
			t.Fatalf("%s %s attribute %s = %q, want %q\nattributes: %#v", res.Type, res.ID, key, got, value, res.Attributes)
		}
	}
}

// hasRoute reports whether a numbered route has the destination and the target.
func hasRoute(res inventory.Resource, destination, target string) bool {
	for n := 1; ; n++ {
		prefix := fmt.Sprintf("route_%d_", n)
		got, ok := res.Attributes[prefix+"destination"]
		if !ok {
			return false
		}
		if got == destination && res.Attributes[prefix+"target"] == target {
			return true
		}
	}
}

func firstZone(t *testing.T, ctx context.Context, region string) string {
	t.Helper()
	az, err := awsCLI(ctx, "ec2", "describe-availability-zones", "--query", "AvailabilityZones[0].ZoneName", "--output", "text")
	if err != nil || az == "" || az == "None" {
		return region + "a"
	}
	return az
}

func mustResource(t *testing.T, inv inventory.Inventory, id, resType string) inventory.Resource {
	t.Helper()
	res, ok := resourceByID(inv, id)
	if !ok {
		t.Fatalf("resource %s type %s is missing", id, resType)
	}
	if res.Type != resType {
		t.Fatalf("resource %s type %q, want %q", id, res.Type, resType)
	}
	return res
}

func resourceByID(inv inventory.Inventory, id string) (inventory.Resource, bool) {
	for _, res := range inv.Resources {
		if res.ID == id {
			return res, true
		}
	}
	return inventory.Resource{}, false
}

func hasLink(res inventory.Resource, relation, targetType, targetID string) bool {
	for _, link := range res.Links {
		if link.Relation == relation && link.TargetType == targetType && link.TargetID == targetID {
			return true
		}
	}
	return false
}

func awsText(t *testing.T, ctx context.Context, args ...string) string {
	t.Helper()
	text, err := awsCLI(ctx, args...)
	if err != nil {
		t.Fatal(err)
	}
	if text == "" || text == "None" {
		t.Fatalf("aws %s returned %q", strings.Join(args, " "), text)
	}
	return text
}

func awsOK(t *testing.T, ctx context.Context, args ...string) {
	t.Helper()
	if _, err := awsCLI(ctx, args...); err != nil {
		t.Fatal(err)
	}
}

func awsCLI(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "aws", args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("aws %s: %w\n%s", strings.Join(args, " "), err, text)
	}
	return text, nil
}
