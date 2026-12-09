package network

import (
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// TestSecurityGroupRules checks that each rule source is one numbered entry.
// The entries sort by protocol, from port, to port, then peer.
func TestSecurityGroupRules(t *testing.T) {
	item := ec2types.SecurityGroup{
		GroupId:   aws.String("sg-1"),
		GroupName: aws.String("db"),
		IpPermissions: []ec2types.IpPermission{
			{
				IpProtocol: aws.String("tcp"),
				FromPort:   aws.Int32(5432),
				ToPort:     aws.Int32(5432),
				PrefixListIds: []ec2types.PrefixListId{
					{PrefixListId: aws.String("pl-1")},
					{PrefixListId: aws.String("")},
				},
			},
			{
				IpProtocol: aws.String("tcp"),
				FromPort:   aws.Int32(22),
				ToPort:     aws.Int32(22),
				IpRanges: []ec2types.IpRange{
					{CidrIp: aws.String("0.0.0.0/0")},
					{CidrIp: nil},
				},
				Ipv6Ranges: []ec2types.Ipv6Range{
					{CidrIpv6: aws.String("::/0")},
					{},
				},
			},
			{
				IpProtocol: aws.String("-1"),
				UserIdGroupPairs: []ec2types.UserIdGroupPair{
					{GroupId: aws.String("sg-9"), UserId: aws.String(testAccount)},
					{UserId: aws.String(testAccount)},
				},
			},
			{IpProtocol: aws.String("udp"), FromPort: aws.Int32(53), ToPort: aws.Int32(53)},
		},
		IpPermissionsEgress: []ec2types.IpPermission{
			{
				IpProtocol: aws.String("tcp"),
				FromPort:   aws.Int32(443),
				ToPort:     aws.Int32(443),
				Ipv6Ranges: []ec2types.Ipv6Range{{CidrIpv6: aws.String("::/0")}},
			},
		},
	}
	res, ok := securityGroupResource(item, testAccount, testRegion)
	if !ok {
		t.Fatal("securityGroupResource refused the group")
	}
	want := map[string]string{
		"group_name":           "db",
		"ingress_rule_count":   "4",
		"ingress_1_protocol":   "-1",
		"ingress_1_source":     "sg-9",
		"ingress_2_protocol":   "tcp",
		"ingress_2_from_port":  "22",
		"ingress_2_to_port":    "22",
		"ingress_2_source":     "0.0.0.0/0",
		"ingress_3_protocol":   "tcp",
		"ingress_3_from_port":  "22",
		"ingress_3_to_port":    "22",
		"ingress_3_source":     "::/0",
		"ingress_4_protocol":   "tcp",
		"ingress_4_from_port":  "5432",
		"ingress_4_to_port":    "5432",
		"ingress_4_source":     "pl-1",
		"egress_rule_count":    "1",
		"egress_1_protocol":    "tcp",
		"egress_1_from_port":   "443",
		"egress_1_to_port":     "443",
		"egress_1_destination": "::/0",
	}
	if !reflect.DeepEqual(res.Attributes, want) {
		t.Fatalf("attributes\ngot:  %#v\nwant: %#v", res.Attributes, want)
	}
}

// TestSecurityGroupRulesSortByPortNumber checks that port 80 sorts before port 443.
// A text sort puts 443 first.
func TestSecurityGroupRulesSortByPortNumber(t *testing.T) {
	item := ec2types.SecurityGroup{
		GroupId: aws.String("sg-1"),
		IpPermissions: []ec2types.IpPermission{
			{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/8")}}},
			{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(80), ToPort: aws.Int32(443), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/8")}}},
			{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(80), ToPort: aws.Int32(80), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/8")}}},
		},
	}
	res, _ := securityGroupResource(item, testAccount, testRegion)
	got := []string{
		res.Attributes["ingress_1_from_port"] + "-" + res.Attributes["ingress_1_to_port"],
		res.Attributes["ingress_2_from_port"] + "-" + res.Attributes["ingress_2_to_port"],
		res.Attributes["ingress_3_from_port"] + "-" + res.Attributes["ingress_3_to_port"],
	}
	want := []string{"80-80", "80-443", "443-443"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("port order %v, want %v", got, want)
	}
}

// TestSecurityGroupRuleOrderIsStable checks that the API order does not change the keys.
// A new key order makes a new inventory version.
func TestSecurityGroupRuleOrderIsStable(t *testing.T) {
	first := ec2types.IpPermission{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(22), ToPort: aws.Int32(22), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/8")}}}
	second := ec2types.IpPermission{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(3306), ToPort: aws.Int32(3306), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}}}
	a, _ := securityGroupResource(ec2types.SecurityGroup{GroupId: aws.String("sg-1"), IpPermissions: []ec2types.IpPermission{first, second}}, testAccount, testRegion)
	b, _ := securityGroupResource(ec2types.SecurityGroup{GroupId: aws.String("sg-1"), IpPermissions: []ec2types.IpPermission{second, first}}, testAccount, testRegion)
	if !reflect.DeepEqual(a.Attributes, b.Attributes) {
		t.Fatalf("API order changed the attributes\nfirst:  %#v\nsecond: %#v", a.Attributes, b.Attributes)
	}
}

// TestRouteTableRoutes checks the destination and the target of each route.
// A route with no destination is not stored.
func TestRouteTableRoutes(t *testing.T) {
	item := ec2types.RouteTable{
		RouteTableId: aws.String("rtb-1"),
		Routes: []ec2types.Route{
			{DestinationPrefixListId: aws.String("pl-1"), NatGatewayId: aws.String("nat-1"), State: ec2types.RouteStateActive},
			{DestinationIpv6CidrBlock: aws.String("::/0"), EgressOnlyInternetGatewayId: aws.String("eigw-1")},
			{DestinationCidrBlock: aws.String("10.9.0.0/16"), State: ec2types.RouteStateBlackhole},
			{DestinationCidrBlock: aws.String("10.8.0.0/16"), NetworkInterfaceId: aws.String("eni-2")},
			{DestinationCidrBlock: aws.String("10.7.0.0/16"), InstanceId: aws.String("i-1"), NetworkInterfaceId: aws.String("eni-1")},
			{DestinationCidrBlock: aws.String("10.6.0.0/16"), OdbNetworkArn: aws.String("arn:aws:odb:us-east-1:111122223333:odb-network/odb-1")},
			{DestinationCidrBlock: aws.String("10.5.0.0/16"), CoreNetworkArn: aws.String("arn:aws:networkmanager::111122223333:core-network/core-1")},
			{DestinationCidrBlock: aws.String("10.4.0.0/16"), CarrierGatewayId: aws.String("cagw-1")},
			{DestinationCidrBlock: aws.String("10.3.0.0/16"), LocalGatewayId: aws.String("lgw-1")},
			{DestinationCidrBlock: aws.String("10.2.0.0/16"), VpcPeeringConnectionId: aws.String("pcx-1")},
			{DestinationCidrBlock: aws.String("10.1.0.0/16"), TransitGatewayId: aws.String("tgw-1")},
			{DestinationCidrBlock: aws.String("10.0.0.0/16"), GatewayId: aws.String("local"), State: ec2types.RouteStateActive},
			{GatewayId: aws.String("igw-1")},
		},
	}
	res, ok := routeTableResource(item, testAccount, testRegion)
	if !ok {
		t.Fatal("routeTableResource refused the route table")
	}
	want := map[string]string{
		"route_count":          "12",
		"route_1_destination":  "10.0.0.0/16",
		"route_1_target":       "local",
		"route_1_state":        "active",
		"route_2_destination":  "10.1.0.0/16",
		"route_2_target":       "tgw-1",
		"route_3_destination":  "10.2.0.0/16",
		"route_3_target":       "pcx-1",
		"route_4_destination":  "10.3.0.0/16",
		"route_4_target":       "lgw-1",
		"route_5_destination":  "10.4.0.0/16",
		"route_5_target":       "cagw-1",
		"route_6_destination":  "10.5.0.0/16",
		"route_6_target":       "arn:aws:networkmanager::111122223333:core-network/core-1",
		"route_7_destination":  "10.6.0.0/16",
		"route_7_target":       "arn:aws:odb:us-east-1:111122223333:odb-network/odb-1",
		"route_8_destination":  "10.7.0.0/16",
		"route_8_target":       "i-1",
		"route_9_destination":  "10.8.0.0/16",
		"route_9_target":       "eni-2",
		"route_10_destination": "10.9.0.0/16",
		"route_10_state":       "blackhole",
		"route_11_destination": "::/0",
		"route_11_target":      "eigw-1",
		"route_12_destination": "pl-1",
		"route_12_target":      "nat-1",
		"route_12_state":       "active",
	}
	if !reflect.DeepEqual(res.Attributes, want) {
		t.Fatalf("attributes\ngot:  %#v\nwant: %#v", res.Attributes, want)
	}
}

// TestRouteOrderIsStable checks that two routes to one destination sort by target.
func TestRouteOrderIsStable(t *testing.T) {
	first := ec2types.Route{DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: aws.String("igw-1")}
	second := ec2types.Route{DestinationCidrBlock: aws.String("0.0.0.0/0"), NatGatewayId: aws.String("nat-1")}
	a, _ := routeTableResource(ec2types.RouteTable{RouteTableId: aws.String("rtb-1"), Routes: []ec2types.Route{first, second}}, testAccount, testRegion)
	b, _ := routeTableResource(ec2types.RouteTable{RouteTableId: aws.String("rtb-1"), Routes: []ec2types.Route{second, first}}, testAccount, testRegion)
	if !reflect.DeepEqual(a.Attributes, b.Attributes) {
		t.Fatalf("API order changed the attributes\nfirst:  %#v\nsecond: %#v", a.Attributes, b.Attributes)
	}
	if a.Attributes["route_1_target"] != "igw-1" || a.Attributes["route_2_target"] != "nat-1" {
		t.Fatalf("route order %#v", a.Attributes)
	}
}

// TestRuleWithoutPortSortsFirst checks a rule with no port next to a rule with a port.
// The rule with no port sorts first, so the order does not depend on the API order.
func TestRuleWithoutPortSortsFirst(t *testing.T) {
	open := ec2types.IpPermission{IpProtocol: aws.String("tcp"), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/8")}}}
	from := ec2types.IpPermission{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(22), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/8")}}}
	for _, perms := range [][]ec2types.IpPermission{{open, from}, {from, open}} {
		res, _ := securityGroupResource(ec2types.SecurityGroup{GroupId: aws.String("sg-1"), IpPermissions: perms}, testAccount, testRegion)
		if _, ok := res.Attributes["ingress_1_from_port"]; ok {
			t.Fatalf("the rule with no port is not first: %#v", res.Attributes)
		}
		if res.Attributes["ingress_2_from_port"] != "22" {
			t.Fatalf("the rule with a port is not second: %#v", res.Attributes)
		}
	}
}
