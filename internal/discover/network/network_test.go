package network

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	testAccount = "111122223333"
	testRegion  = "us-east-1"
	testKey     = "AKIATESTSWALEKEY000001"
	testSecret  = "swale-test-secret-value"
	testToken   = "swale-test-session-token"
)

var errAPI = errors.New("api failed")

func TestDiscoverReadsEveryPage(t *testing.T) {
	client := &fakeAPI{
		dns: map[string][2]*bool{
			"vpc-1": {aws.Bool(true), aws.Bool(false)},
		},
		flowLogs: pages[ec2types.FlowLog]{items: [][]ec2types.FlowLog{
			{
				{
					FlowLogId:          aws.String("fl-2"),
					ResourceId:         aws.String("vpc-1"),
					FlowLogStatus:      aws.String("ACTIVE"),
					DeliverLogsStatus:  aws.String("SUCCESS"),
					LogDestinationType: ec2types.LogDestinationTypeS3,
					TrafficType:        ec2types.TrafficTypeReject,
				},
				{FlowLogId: aws.String("fl-subnet"), ResourceId: aws.String("subnet-1"), TrafficType: ec2types.TrafficTypeAll},
				{FlowLogId: aws.String("fl-orphan"), ResourceId: aws.String("vpc-gone"), TrafficType: ec2types.TrafficTypeAll},
				{FlowLogId: aws.String("fl-none")},
			},
			{
				{
					FlowLogId:   aws.String("fl-1"),
					ResourceId:  aws.String("vpc-1"),
					TrafficType: ec2types.TrafficTypeAll,
				},
			},
		}},
		vpcs: pages[ec2types.Vpc]{items: [][]ec2types.Vpc{
			{
				{
					VpcId:           aws.String("vpc-1"),
					CidrBlock:       aws.String("10.0.0.0/16"),
					DhcpOptionsId:   aws.String("dopt-1"),
					InstanceTenancy: ec2types.TenancyDefault,
					IsDefault:       aws.Bool(false),
					OwnerId:         aws.String(testAccount),
					State:           ec2types.VpcStateAvailable,
					Tags: []ec2types.Tag{
						{Key: aws.String(""), Value: aws.String("skip")},
						{Key: nil, Value: aws.String("skip")},
						{Key: aws.String("Name"), Value: aws.String("main")},
					},
				},
				{VpcId: aws.String(""), CidrBlock: aws.String("10.9.0.0/16")},
			},
			{
				{
					VpcId:     aws.String("vpc-2"),
					IsDefault: aws.Bool(true),
					State:     ec2types.VpcStateAvailable,
					Tags: []ec2types.Tag{
						{Key: aws.String("Name"), Value: aws.String("first")},
						{Key: aws.String("Name"), Value: aws.String("renamed")},
						{Key: aws.String("Empty"), Value: nil},
					},
				},
			},
		}},
		subnets: pages[ec2types.Subnet]{items: [][]ec2types.Subnet{
			{
				{
					SubnetId:            aws.String("subnet-1"),
					SubnetArn:           aws.String("arn:aws:ec2:eu-west-1:111122223333:subnet/subnet-1"),
					VpcId:               aws.String("vpc-1"),
					CidrBlock:           aws.String("10.0.1.0/24"),
					AvailabilityZone:    aws.String("us-east-1a"),
					AvailabilityZoneId:  aws.String("use1-az1"),
					State:               ec2types.SubnetStateAvailable,
					MapPublicIpOnLaunch: aws.Bool(true),
					DefaultForAz:        aws.Bool(false),
					OwnerId:             aws.String(testAccount),
					Tags:                []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("public")}},
				},
				{
					SubnetId:            aws.String("subnet-2"),
					MapPublicIpOnLaunch: aws.Bool(false),
					State:               ec2types.SubnetStatePending,
				},
				{CidrBlock: aws.String("10.9.9.0/28")},
			},
			{
				{
					SubnetId:  aws.String("subnet-3"),
					VpcId:     aws.String("vpc-1"),
					CidrBlock: aws.String("10.0.2.0/24"),
				},
			},
		}},
		routeTables: pages[ec2types.RouteTable]{items: [][]ec2types.RouteTable{
			{
				{
					RouteTableId: aws.String("rtb-1"),
					VpcId:        aws.String("vpc-1"),
					OwnerId:      aws.String(testAccount),
					Routes: []ec2types.Route{
						{DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: aws.String("igw-1"), State: ec2types.RouteStateActive},
						{DestinationCidrBlock: aws.String("10.0.0.0/16"), GatewayId: aws.String("local"), State: ec2types.RouteStateActive},
					},
					Associations: []ec2types.RouteTableAssociation{
						{SubnetId: aws.String("subnet-1")},
						{Main: aws.Bool(true), GatewayId: aws.String("igw-1")},
						{SubnetId: aws.String("")},
						{},
					},
					Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("main")}},
				},
				{},
			},
			{
				{
					RouteTableId: aws.String("rtb-2"),
					Associations: []ec2types.RouteTableAssociation{
						{Main: aws.Bool(false), SubnetId: aws.String("subnet-2")},
					},
				},
				{
					RouteTableId: aws.String("rtb-3"),
					VpcId:        aws.String("vpc-2"),
				},
			},
		}},
		internetGateways: pages[ec2types.InternetGateway]{items: [][]ec2types.InternetGateway{
			{
				{
					InternetGatewayId: aws.String("igw-1"),
					OwnerId:           aws.String(testAccount),
					Attachments: []ec2types.InternetGatewayAttachment{
						{VpcId: aws.String("vpc-1")},
					},
					Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("edge")}},
				},
				{InternetGatewayId: aws.String("igw-2")},
				{},
			},
			{
				{
					InternetGatewayId: aws.String("igw-3"),
					Attachments: []ec2types.InternetGatewayAttachment{
						{VpcId: aws.String("vpc-1")},
						{VpcId: aws.String("vpc-2")},
					},
				},
				{
					InternetGatewayId: aws.String("igw-4"),
					Attachments: []ec2types.InternetGatewayAttachment{
						{VpcId: aws.String("")},
						{},
					},
				},
			},
		}},
		natGateways: pages[ec2types.NatGateway]{items: [][]ec2types.NatGateway{
			{
				{
					NatGatewayAddresses: []ec2types.NatGatewayAddress{{AllocationId: aws.String("eipalloc-test")}},
					NatGatewayId:        aws.String("nat-1"),
					State:               ec2types.NatGatewayStateAvailable,
					VpcId:               aws.String("vpc-1"),
					SubnetId:            aws.String("subnet-1"),
					ConnectivityType:    ec2types.ConnectivityTypePublic,
					Tags:                []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("nat")}},
				},
				{
					NatGatewayId: aws.String("nat-deleted"),
					State:        ec2types.NatGatewayStateDeleted,
					VpcId:        aws.String("vpc-1"),
					SubnetId:     aws.String("subnet-1"),
				},
				{State: ec2types.NatGatewayStateAvailable},
			},
			{
				{
					NatGatewayId: aws.String("nat-2"),
					State:        ec2types.NatGatewayStatePending,
				},
				{
					NatGatewayId:     aws.String("nat-3"),
					State:            ec2types.NatGatewayStateFailed,
					VpcId:            aws.String("vpc-2"),
					SubnetId:         aws.String("subnet-3"),
					ConnectivityType: ec2types.ConnectivityTypePrivate,
				},
			},
		}},
		securityGroups: pages[ec2types.SecurityGroup]{items: [][]ec2types.SecurityGroup{
			{
				{
					GroupId:          aws.String("sg-1"),
					SecurityGroupArn: aws.String("arn:aws:ec2:eu-west-1:111122223333:security-group/sg-1"),
					VpcId:            aws.String("vpc-1"),
					GroupName:        aws.String("web"),
					Description:      aws.String("http"),
					OwnerId:          aws.String(testAccount),
					Tags:             []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("web")}},
					IpPermissions: []ec2types.IpPermission{{
						IpProtocol: aws.String("tcp"),
						FromPort:   aws.Int32(443),
						ToPort:     aws.Int32(443),
						IpRanges:   []ec2types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}},
					}},
					IpPermissionsEgress: []ec2types.IpPermission{{
						IpProtocol: aws.String("-1"),
						IpRanges:   []ec2types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}},
					}},
				},
				{
					GroupId:   aws.String("sg-2"),
					GroupName: aws.String("classic"),
				},
				{GroupName: aws.String("skip")},
			},
			{
				{
					GroupId:     aws.String("sg-3"),
					VpcId:       aws.String("vpc-2"),
					GroupName:   aws.String("db"),
					Description: aws.String(""),
				},
			},
		}},
	}

	got, err := collect(context.Background(), client, awsread.Caller{AccountID: testAccount, Region: testRegion})
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	want := inventory.Inventory{Resources: []inventory.Resource{
		resource(TypeVPC, "vpc-1", "arn:aws:ec2:us-east-1:111122223333:vpc/vpc-1", map[string]string{"Name": "main"}, map[string]string{
			"cidr_block":                  "10.0.0.0/16",
			"dhcp_options_id":             "dopt-1",
			"enable_dns_hostnames":        "true",
			"enable_dns_support":          "false",
			"flow_log_count":              "2",
			"flow_log_1_id":               "fl-1",
			"flow_log_1_traffic_type":     "ALL",
			"flow_log_2_id":               "fl-2",
			"flow_log_2_status":           "ACTIVE",
			"flow_log_2_deliver_status":   "SUCCESS",
			"flow_log_2_destination_type": "s3",
			"flow_log_2_traffic_type":     "REJECT",
			"instance_tenancy":            "default",
			"is_default":                  "false",
			"owner_id":                    testAccount,
			"state":                       "available",
		}, nil),
		resource(TypeVPC, "vpc-2", "arn:aws:ec2:us-east-1:111122223333:vpc/vpc-2", map[string]string{"Name": "renamed", "Empty": ""}, map[string]string{
			"flow_log_count": "0",
			"is_default":     "true",
			"state":          "available",
		}, nil),
		resource(TypeSubnet, "subnet-1", "arn:aws:ec2:eu-west-1:111122223333:subnet/subnet-1", map[string]string{"Name": "public"}, map[string]string{
			"availability_zone":       "us-east-1a",
			"availability_zone_id":    "use1-az1",
			"cidr_block":              "10.0.1.0/24",
			"default_for_az":          "false",
			"map_public_ip_on_launch": "true",
			"owner_id":                testAccount,
			"state":                   "available",
		}, []inventory.Link{memberOf("vpc-1")}),
		resource(TypeSubnet, "subnet-2", "arn:aws:ec2:us-east-1:111122223333:subnet/subnet-2", nil, map[string]string{
			"map_public_ip_on_launch": "false",
			"state":                   "pending",
		}, nil),
		resource(TypeSubnet, "subnet-3", "arn:aws:ec2:us-east-1:111122223333:subnet/subnet-3", nil, map[string]string{
			"cidr_block": "10.0.2.0/24",
		}, []inventory.Link{memberOf("vpc-1")}),
		resource(TypeRouteTable, "rtb-1", "arn:aws:ec2:us-east-1:111122223333:route-table/rtb-1", map[string]string{"Name": "main"}, map[string]string{
			"main":                "true",
			"owner_id":            testAccount,
			"route_count":         "2",
			"route_1_destination": "0.0.0.0/0",
			"route_1_target":      "igw-1",
			"route_1_state":       "active",
			"route_2_destination": "10.0.0.0/16",
			"route_2_target":      "local",
			"route_2_state":       "active",
		}, []inventory.Link{memberOf("vpc-1"), usesSubnet("subnet-1")}),
		resource(TypeRouteTable, "rtb-2", "arn:aws:ec2:us-east-1:111122223333:route-table/rtb-2", nil, map[string]string{
			"main":        "false",
			"route_count": "0",
		}, []inventory.Link{usesSubnet("subnet-2")}),
		resource(TypeRouteTable, "rtb-3", "arn:aws:ec2:us-east-1:111122223333:route-table/rtb-3", nil, map[string]string{
			"route_count": "0",
		}, []inventory.Link{memberOf("vpc-2")}),
		resource(TypeInternetGateway, "igw-1", "arn:aws:ec2:us-east-1:111122223333:internet-gateway/igw-1", map[string]string{"Name": "edge"}, map[string]string{
			"owner_id": testAccount,
		}, []inventory.Link{memberOf("vpc-1")}),
		resource(TypeInternetGateway, "igw-2", "arn:aws:ec2:us-east-1:111122223333:internet-gateway/igw-2", nil, nil, nil),
		resource(TypeInternetGateway, "igw-3", "arn:aws:ec2:us-east-1:111122223333:internet-gateway/igw-3", nil, nil, []inventory.Link{memberOf("vpc-1"), memberOf("vpc-2")}),
		resource(TypeInternetGateway, "igw-4", "arn:aws:ec2:us-east-1:111122223333:internet-gateway/igw-4", nil, nil, nil),
		resource(TypeNATGateway, "nat-1", "arn:aws:ec2:us-east-1:111122223333:natgateway/nat-1", map[string]string{"Name": "nat"}, map[string]string{
			"allocation_id":     "eipalloc-test",
			"connectivity_type": "public",
			"state":             "available",
		}, []inventory.Link{memberOf("vpc-1"), usesSubnet("subnet-1")}),
		resource(TypeNATGateway, "nat-2", "arn:aws:ec2:us-east-1:111122223333:natgateway/nat-2", nil, map[string]string{
			"state": "pending",
		}, nil),
		resource(TypeNATGateway, "nat-3", "arn:aws:ec2:us-east-1:111122223333:natgateway/nat-3", nil, map[string]string{
			"connectivity_type": "private",
			"state":             "failed",
		}, []inventory.Link{memberOf("vpc-2"), usesSubnet("subnet-3")}),
		resource(TypeSecurityGroup, "sg-1", "arn:aws:ec2:eu-west-1:111122223333:security-group/sg-1", map[string]string{"Name": "web"}, map[string]string{
			"description":          "http",
			"egress_rule_count":    "1",
			"egress_1_destination": "0.0.0.0/0",
			"egress_1_protocol":    "-1",
			"group_name":           "web",
			"ingress_rule_count":   "1",
			"ingress_1_from_port":  "443",
			"ingress_1_protocol":   "tcp",
			"ingress_1_source":     "0.0.0.0/0",
			"ingress_1_to_port":    "443",
			"owner_id":             testAccount,
		}, []inventory.Link{memberOf("vpc-1")}),
		resource(TypeSecurityGroup, "sg-2", "arn:aws:ec2:us-east-1:111122223333:security-group/sg-2", nil, map[string]string{
			"egress_rule_count":  "0",
			"group_name":         "classic",
			"ingress_rule_count": "0",
		}, nil),
		resource(TypeSecurityGroup, "sg-3", "arn:aws:ec2:us-east-1:111122223333:security-group/sg-3", nil, map[string]string{
			"egress_rule_count":  "0",
			"group_name":         "db",
			"ingress_rule_count": "0",
		}, []inventory.Link{memberOf("vpc-2")}),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collect result\ngot:  %#v\nwant: %#v", got, want)
	}

	var buf bytes.Buffer
	if err := inventory.Encode(&buf, got); err != nil {
		t.Fatalf("Encode: unexpected error: %v", err)
	}
	decoded, err := inventory.Decode(&buf)
	if err != nil {
		t.Fatalf("Decode: unexpected error: %v", err)
	}
	if !reflect.DeepEqual(decoded, got) {
		t.Fatalf("round trip changed the inventory\ngot:  %#v\nwant: %#v", decoded, got)
	}

	assertTokens(t, "DescribeVpcs", client.vpcs.tokens, "vpcs-page-2")
	assertTokens(t, "DescribeSubnets", client.subnets.tokens, "subnets-page-2")
	assertTokens(t, "DescribeRouteTables", client.routeTables.tokens, "route-tables-page-2")
	assertTokens(t, "DescribeInternetGateways", client.internetGateways.tokens, "internet-gateways-page-2")
	assertTokens(t, "DescribeNatGateways", client.natGateways.tokens, "nat-gateways-page-2")
	assertTokens(t, "DescribeSecurityGroups", client.securityGroups.tokens, "security-groups-page-2")
	assertTokens(t, "DescribeFlowLogs", client.flowLogs.tokens, "flow-logs-page-2")

	wantAttributes := []string{
		"vpc-1 enableDnsHostnames", "vpc-1 enableDnsSupport",
		"vpc-2 enableDnsHostnames", "vpc-2 enableDnsSupport",
	}
	if !reflect.DeepEqual(client.vpcAttributes, wantAttributes) {
		t.Fatalf("VPC attribute reads %v, want %v", client.vpcAttributes, wantAttributes)
	}

	wantCalls := []string{
		"DescribeVpcs", "DescribeVpcs",
		"DescribeVpcAttribute", "DescribeVpcAttribute", "DescribeVpcAttribute", "DescribeVpcAttribute",
		"DescribeFlowLogs", "DescribeFlowLogs",
		"DescribeSubnets", "DescribeSubnets",
		"DescribeRouteTables", "DescribeRouteTables",
		"DescribeInternetGateways", "DescribeInternetGateways",
		"DescribeNatGateways", "DescribeNatGateways",
		"DescribeSecurityGroups", "DescribeSecurityGroups",
	}
	if !reflect.DeepEqual(client.calls, wantCalls) {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
	for _, call := range client.calls {
		if !strings.HasPrefix(call, "Describe") {
			t.Fatalf("call %s is not a Describe call", call)
		}
	}
}

func TestCollectDropsAPartialPage(t *testing.T) {
	client := &fakeAPI{
		failOp:   "DescribeSubnets",
		failCall: 1,
		vpcs: pages[ec2types.Vpc]{items: [][]ec2types.Vpc{
			{{VpcId: aws.String("vpc-1"), IsDefault: aws.Bool(false)}},
		}},
		subnets: pages[ec2types.Subnet]{items: [][]ec2types.Subnet{
			{{SubnetId: aws.String("subnet-1"), VpcId: aws.String("vpc-1")}},
			{{SubnetId: aws.String("subnet-2"), VpcId: aws.String("vpc-1")}},
		}},
	}
	got, err := collect(context.Background(), client, awsread.Caller{AccountID: testAccount, Region: testRegion})
	if !errors.Is(err, errAPI) {
		t.Fatalf("collect error %v does not wrap %v", err, errAPI)
	}
	if !strings.Contains(err.Error(), "describe subnets") {
		t.Fatalf("collect error %q does not name subnets", err)
	}
	if !reflect.DeepEqual(got, inventory.Inventory{}) {
		t.Fatalf("collect returned %#v on error", got)
	}
	wantCalls := []string{"DescribeVpcs", "DescribeVpcAttribute", "DescribeVpcAttribute", "DescribeFlowLogs", "DescribeSubnets", "DescribeSubnets"}
	if !reflect.DeepEqual(client.calls, wantCalls) {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
}

func TestCollectReportsAPIError(t *testing.T) {
	vpcReads := []string{"DescribeVpcs", "DescribeVpcAttribute", "DescribeVpcAttribute", "DescribeFlowLogs"}
	cases := []struct {
		op       string
		failCall int
		text     string
		calls    []string
	}{
		{op: "DescribeVpcs", text: "describe vpcs", calls: []string{"DescribeVpcs"}},
		{op: "DescribeVpcAttribute", text: "describe vpc attribute enableDnsHostnames for vpc-1", calls: []string{"DescribeVpcs", "DescribeVpcAttribute"}},
		{op: "DescribeVpcAttribute", failCall: 1, text: "describe vpc attribute enableDnsSupport for vpc-1", calls: []string{"DescribeVpcs", "DescribeVpcAttribute", "DescribeVpcAttribute"}},
		{op: "DescribeFlowLogs", text: "describe flow logs", calls: vpcReads},
		{op: "DescribeSubnets", text: "describe subnets", calls: append(slices.Clone(vpcReads), "DescribeSubnets")},
		{op: "DescribeRouteTables", text: "describe route tables", calls: append(slices.Clone(vpcReads), "DescribeSubnets", "DescribeRouteTables")},
		{op: "DescribeInternetGateways", text: "describe internet gateways", calls: append(slices.Clone(vpcReads), "DescribeSubnets", "DescribeRouteTables", "DescribeInternetGateways")},
		{op: "DescribeNatGateways", text: "describe nat gateways", calls: append(slices.Clone(vpcReads), "DescribeSubnets", "DescribeRouteTables", "DescribeInternetGateways", "DescribeNatGateways")},
		{op: "DescribeSecurityGroups", text: "describe security groups", calls: append(slices.Clone(vpcReads), "DescribeSubnets", "DescribeRouteTables", "DescribeInternetGateways", "DescribeNatGateways", "DescribeSecurityGroups")},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			client := &fakeAPI{
				failOp:   tc.op,
				failCall: tc.failCall,
				vpcs:     pages[ec2types.Vpc]{items: [][]ec2types.Vpc{{{VpcId: aws.String("vpc-1")}}}},
			}
			got, err := collect(context.Background(), client, awsread.Caller{AccountID: testAccount, Region: testRegion})
			if !errors.Is(err, errAPI) {
				t.Fatalf("collect error %v does not wrap %v", err, errAPI)
			}
			if !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("collect error %q does not contain %q", err, tc.text)
			}
			if !reflect.DeepEqual(got, inventory.Inventory{}) {
				t.Fatalf("collect returned %#v on error", got)
			}
			if !reflect.DeepEqual(client.calls, tc.calls) {
				t.Fatalf("calls %v, want %v", client.calls, tc.calls)
			}
		})
	}
}

func TestCollectEmptyAccount(t *testing.T) {
	client := &fakeAPI{
		vpcs: pages[ec2types.Vpc]{items: [][]ec2types.Vpc{
			{{VpcId: aws.String("vpc-1")}},
		}},
	}
	got, err := collect(context.Background(), client, awsread.Caller{})
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	if len(got.Resources) != 1 {
		t.Fatalf("got %d resources", len(got.Resources))
	}
	if got.Resources[0].Account != "" || got.Resources[0].Region != "" {
		t.Fatalf("account %q region %q", got.Resources[0].Account, got.Resources[0].Region)
	}
	if got.Resources[0].ARN != "arn:aws:ec2:::vpc/vpc-1" {
		t.Fatalf("ARN %q", got.Resources[0].ARN)
	}
}

func TestDiscoverRejectsNilInput(t *testing.T) {
	_, err := Discover(context.Background(), nil)
	if !errors.Is(err, ErrNilSession) {
		t.Fatalf("Discover error %v does not wrap %v", err, ErrNilSession)
	}
	if !strings.HasPrefix(err.Error(), "discover network:") {
		t.Fatalf("Discover error %q", err)
	}

	setTestAWSEnv(t)
	sess := openSession(t, nil)
	_, err = Discover(nil, sess)
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("Discover error %v does not wrap %v", err, ErrNilContext)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &denyClient{}
	sess = openSession(t, client)
	_, err = Discover(ctx, sess)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Discover error %v does not wrap %v", err, context.Canceled)
	}
	if client.calls != 0 {
		t.Fatalf("Discover made %d network call(s)", client.calls)
	}
}

func TestDiscoverCallerError(t *testing.T) {
	setTestAWSEnv(t)
	client := &scriptClient{fn: func(*http.Request) (*http.Response, error) {
		return nil, errors.New("transport failed")
	}}
	sess := openSession(t, client)
	_, err := Discover(context.Background(), sess)
	if err == nil {
		t.Fatal("Discover: got no error, want an error")
	}
	if !strings.Contains(err.Error(), "discover network:") {
		t.Fatalf("Discover error %q", err)
	}
	if !strings.Contains(err.Error(), "get caller identity") {
		t.Fatalf("Discover error %q does not name the caller", err)
	}
}

func TestDiscoverReadsWithNoWrite(t *testing.T) {
	setTestAWSEnv(t)
	client := &scriptClient{fn: func(req *http.Request) (*http.Response, error) {
		action := requestAction(req)
		if action == "GetCallerIdentity" {
			return xmlResponse(callerIdentityXML(testAccount)), nil
		}
		if strings.HasPrefix(action, "Describe") {
			return emptyOK(), nil
		}
		return nil, errors.New("refused action " + action)
	}}
	sess := openSession(t, client)
	got, err := Discover(context.Background(), sess)
	if err != nil {
		t.Fatalf("Discover: unexpected error: %v\nactions: %v", err, client.actions)
	}
	if got.Resources == nil || len(got.Resources) != 0 {
		t.Fatalf("resources %#v, want an empty list", got.Resources)
	}
	saw := map[string]int{}
	for _, action := range client.actions {
		if action != "GetCallerIdentity" && !strings.HasPrefix(action, "Describe") {
			t.Fatalf("action %q is not a read", action)
		}
		saw[action]++
	}
	for _, action := range []string{
		"GetCallerIdentity",
		"DescribeVpcs",
		"DescribeSubnets",
		"DescribeRouteTables",
		"DescribeInternetGateways",
		"DescribeNatGateways",
		"DescribeSecurityGroups",
		"DescribeFlowLogs",
	} {
		if saw[action] == 0 {
			t.Fatalf("actions %v do not include %s", client.actions, action)
		}
	}
}

func TestDiscoverDescribeError(t *testing.T) {
	setTestAWSEnv(t)
	client := &scriptClient{fn: func(req *http.Request) (*http.Response, error) {
		action := requestAction(req)
		if action == "GetCallerIdentity" {
			return xmlResponse(callerIdentityXML(testAccount)), nil
		}
		return nil, errAPI
	}}
	sess := openSession(t, client)
	got, err := Discover(context.Background(), sess)
	if !errors.Is(err, errAPI) {
		t.Fatalf("Discover error %v does not wrap %v", err, errAPI)
	}
	if !strings.Contains(err.Error(), "describe vpcs") {
		t.Fatalf("Discover error %q does not name vpcs", err)
	}
	if !reflect.DeepEqual(got, inventory.Inventory{}) {
		t.Fatalf("Discover returned %#v on error", got)
	}
}

func TestSessionRefusesCreateVpc(t *testing.T) {
	setTestAWSEnv(t)
	client := &denyClient{}
	sess := openSession(t, client)
	_, err := ec2.NewFromConfig(sess.Config()).CreateVpc(context.Background(), &ec2.CreateVpcInput{
		CidrBlock: aws.String("10.0.0.0/16"),
	})
	if !errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("CreateVpc error %v does not wrap %v", err, awsread.ErrNotReadOnly)
	}
	if client.calls != 0 {
		t.Fatalf("CreateVpc made %d network call(s)", client.calls)
	}
}

func assertTokens(t *testing.T, op string, got []string, pageToken string) {
	t.Helper()
	want := []string{"", pageToken}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s tokens %v, want %v", op, got, want)
	}
}

func resource(resType, id, arn string, tags, attrs map[string]string, links []inventory.Link) inventory.Resource {
	return inventory.Resource{
		Type:       resType,
		ID:         id,
		ARN:        arn,
		Account:    testAccount,
		Region:     testRegion,
		Managed:    inventory.StatusUnknown,
		Tags:       tags,
		Attributes: attrs,
		Links:      links,
	}
}

func memberOf(vpcID string) inventory.Link {
	return inventory.Link{Relation: RelationMemberOf, TargetType: TypeVPC, TargetID: vpcID}
}

func usesSubnet(subnetID string) inventory.Link {
	return inventory.Link{Relation: RelationUses, TargetType: TypeSubnet, TargetID: subnetID}
}

type pages[T any] struct {
	items  [][]T
	tokens []string
	n      int
}

func (p *pages[T]) next(token *string, label string) ([]T, *string) {
	p.tokens = append(p.tokens, aws.ToString(token))
	var items []T
	if p.n < len(p.items) {
		items = p.items[p.n]
	}
	var next *string
	if p.n+1 < len(p.items) {
		next = aws.String(label)
	}
	p.n++
	return items, next
}

type fakeAPI struct {
	failOp   string
	failCall int
	calls    []string

	vpcs             pages[ec2types.Vpc]
	subnets          pages[ec2types.Subnet]
	routeTables      pages[ec2types.RouteTable]
	internetGateways pages[ec2types.InternetGateway]
	natGateways      pages[ec2types.NatGateway]
	securityGroups   pages[ec2types.SecurityGroup]
	flowLogs         pages[ec2types.FlowLog]

	// dns maps a VPC ID to the DNS host names value and the DNS support value.
	// A nil value sends no value for that attribute.
	dns           map[string][2]*bool
	vpcAttributes []string
	vpcAttrCalls  int
}

func (f *fakeAPI) DescribeVpcAttribute(_ context.Context, in *ec2.DescribeVpcAttributeInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcAttributeOutput, error) {
	f.vpcAttributes = append(f.vpcAttributes, aws.ToString(in.VpcId)+" "+string(in.Attribute))
	f.vpcAttrCalls++
	if err := f.hit("DescribeVpcAttribute", f.vpcAttrCalls-1); err != nil {
		return nil, err
	}
	values := f.dns[aws.ToString(in.VpcId)]
	out := &ec2.DescribeVpcAttributeOutput{VpcId: in.VpcId}
	switch in.Attribute {
	case ec2types.VpcAttributeNameEnableDnsHostnames:
		if values[0] != nil {
			out.EnableDnsHostnames = &ec2types.AttributeBooleanValue{Value: values[0]}
		}
	case ec2types.VpcAttributeNameEnableDnsSupport:
		if values[1] != nil {
			out.EnableDnsSupport = &ec2types.AttributeBooleanValue{Value: values[1]}
		}
	}
	return out, nil
}

func (f *fakeAPI) DescribeFlowLogs(_ context.Context, in *ec2.DescribeFlowLogsInput, _ ...func(*ec2.Options)) (*ec2.DescribeFlowLogsOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.flowLogs.next(token, "flow-logs-page-2")
	if err := f.hit("DescribeFlowLogs", f.flowLogs.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeFlowLogsOutput{FlowLogs: items, NextToken: next}, nil
}

func (f *fakeAPI) DescribeVpcs(_ context.Context, in *ec2.DescribeVpcsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.vpcs.next(token, "vpcs-page-2")
	if err := f.hit("DescribeVpcs", f.vpcs.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeVpcsOutput{Vpcs: items, NextToken: next}, nil
}

func (f *fakeAPI) DescribeSubnets(_ context.Context, in *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.subnets.next(token, "subnets-page-2")
	if err := f.hit("DescribeSubnets", f.subnets.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeSubnetsOutput{Subnets: items, NextToken: next}, nil
}

func (f *fakeAPI) DescribeRouteTables(_ context.Context, in *ec2.DescribeRouteTablesInput, _ ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.routeTables.next(token, "route-tables-page-2")
	if err := f.hit("DescribeRouteTables", f.routeTables.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeRouteTablesOutput{RouteTables: items, NextToken: next}, nil
}

func (f *fakeAPI) DescribeInternetGateways(_ context.Context, in *ec2.DescribeInternetGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeInternetGatewaysOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.internetGateways.next(token, "internet-gateways-page-2")
	if err := f.hit("DescribeInternetGateways", f.internetGateways.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeInternetGatewaysOutput{InternetGateways: items, NextToken: next}, nil
}

func (f *fakeAPI) DescribeNatGateways(_ context.Context, in *ec2.DescribeNatGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeNatGatewaysOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.natGateways.next(token, "nat-gateways-page-2")
	if err := f.hit("DescribeNatGateways", f.natGateways.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeNatGatewaysOutput{NatGateways: items, NextToken: next}, nil
}

func (f *fakeAPI) DescribeSecurityGroups(_ context.Context, in *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	var token *string
	if in != nil {
		token = in.NextToken
	}
	items, next := f.securityGroups.next(token, "security-groups-page-2")
	if err := f.hit("DescribeSecurityGroups", f.securityGroups.n-1); err != nil {
		return nil, err
	}
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: items, NextToken: next}, nil
}

func (f *fakeAPI) hit(op string, n int) error {
	f.calls = append(f.calls, op)
	if f.failOp == op && n == f.failCall {
		return errAPI
	}
	return nil
}

type denyClient struct {
	calls int
}

func (c *denyClient) Do(*http.Request) (*http.Response, error) {
	c.calls++
	return nil, errors.New("network call")
}

type scriptClient struct {
	actions []string
	fn      func(*http.Request) (*http.Response, error)
}

func (c *scriptClient) Do(req *http.Request) (*http.Response, error) {
	c.actions = append(c.actions, requestAction(req))
	return c.fn(req)
}

func requestAction(req *http.Request) string {
	if req == nil {
		return ""
	}
	if req.URL != nil {
		if action := req.URL.Query().Get("Action"); action != "" {
			return action
		}
	}
	if req.Body == nil {
		return ""
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return ""
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return ""
	}
	return values.Get("Action")
}

func xmlResponse(body string) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        http.StatusText(http.StatusOK),
		Header:        http.Header{"Content-Type": []string{"text/xml"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func emptyOK() *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        http.StatusText(http.StatusOK),
		Header:        http.Header{"Content-Type": []string{"text/xml"}},
		Body:          io.NopCloser(strings.NewReader("")),
		ContentLength: 0,
	}
}

func callerIdentityXML(account string) string {
	return "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>" + account + "</Account><Arn>arn:aws:iam::" + account + ":user/discovery</Arn><UserId>AIDATEST</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"
}

func setTestAWSEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	credFile := filepath.Join(dir, "credentials")
	configFile := filepath.Join(dir, "config")
	if err := os.WriteFile(credFile, []byte("[default]\naws_access_key_id = AKIATESTFROMFILE000000\naws_secret_access_key = file-secret-not-used\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configFile, []byte("[default]\nregion = ap-southeast-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", testKey)
	t.Setenv("AWS_SECRET_ACCESS_KEY", testSecret)
	t.Setenv("AWS_SESSION_TOKEN", testToken)
	t.Setenv("AWS_REGION", testRegion)
	t.Setenv("AWS_DEFAULT_REGION", testRegion)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_SDK_LOAD_CONFIG", "")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credFile)
	t.Setenv("AWS_CONFIG_FILE", configFile)
	t.Setenv("AWS_ENDPOINT_URL", "https://127.0.0.1:9297")
	t.Setenv("AWS_CA_BUNDLE", "")
}

func openSession(t *testing.T, httpClient aws.HTTPClient) *awsread.Session {
	t.Helper()
	sess, err := awsread.Open(context.Background(), awsread.Settings{HTTPClient: httpClient})
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	return sess
}
