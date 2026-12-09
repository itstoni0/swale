// Package network discovers VPCs, subnets, route tables, internet gateways, NAT gateways, and security groups.
// The package also reads the VPC DNS attributes, the VPC flow logs, the routes, and the security group rules.
// The package calls EC2 through an awsread session.
// The read-only check on that session refuses a write.
// Discover reads one account and one Region.
// Discover returns inventory values.
// Discover does not store the resources.
package network

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why Discover refused the call.
var (
	ErrNilSession = errors.New("session is nil")
	ErrNilContext = errors.New("context is nil")
)

// These type names are the inventory resource types for the network.
const (
	TypeVPC             = "aws_vpc"
	TypeSubnet          = "aws_subnet"
	TypeRouteTable      = "aws_route_table"
	TypeInternetGateway = "aws_internet_gateway"
	TypeNATGateway      = "aws_nat_gateway"
	TypeSecurityGroup   = "aws_security_group"
)

// These relation names are the inventory link relations for the network.
const (
	RelationMemberOf = "member_of"
	RelationUses     = "uses"
)

// api is the EC2 read API that Discover calls.
// Each method is a Describe operation.
type api interface {
	DescribeVpcs(context.Context, *ec2.DescribeVpcsInput, ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error)
	DescribeSubnets(context.Context, *ec2.DescribeSubnetsInput, ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error)
	DescribeRouteTables(context.Context, *ec2.DescribeRouteTablesInput, ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error)
	DescribeInternetGateways(context.Context, *ec2.DescribeInternetGatewaysInput, ...func(*ec2.Options)) (*ec2.DescribeInternetGatewaysOutput, error)
	DescribeNatGateways(context.Context, *ec2.DescribeNatGatewaysInput, ...func(*ec2.Options)) (*ec2.DescribeNatGatewaysOutput, error)
	DescribeSecurityGroups(context.Context, *ec2.DescribeSecurityGroupsInput, ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error)
	DescribeVpcAttribute(context.Context, *ec2.DescribeVpcAttributeInput, ...func(*ec2.Options)) (*ec2.DescribeVpcAttributeOutput, error)
	DescribeFlowLogs(context.Context, *ec2.DescribeFlowLogsInput, ...func(*ec2.Options)) (*ec2.DescribeFlowLogsOutput, error)
}

// dnsAttributes are the VPC attributes that Discover reads with DescribeVpcAttribute.
// Each value is one call for each VPC.
var dnsAttributes = []struct {
	name ec2types.VpcAttributeName
	key  string
	pick func(*ec2.DescribeVpcAttributeOutput) *ec2types.AttributeBooleanValue
}{
	{
		name: ec2types.VpcAttributeNameEnableDnsHostnames,
		key:  "enable_dns_hostnames",
		pick: func(out *ec2.DescribeVpcAttributeOutput) *ec2types.AttributeBooleanValue {
			return out.EnableDnsHostnames
		},
	},
	{
		name: ec2types.VpcAttributeNameEnableDnsSupport,
		key:  "enable_dns_support",
		pick: func(out *ec2.DescribeVpcAttributeOutput) *ec2types.AttributeBooleanValue {
			return out.EnableDnsSupport
		},
	},
}

// Discover reads the network resources in the session account and Region.
// Discover reads every API page.
// Discover returns the resources in type order.
// The order is VPC, subnet, route table, internet gateway, NAT gateway, then security group.
// A subnet, a route table, an internet gateway, a NAT gateway, and a security group link to the VPC.
// The link relation is member_of.
// A route table links to each associated subnet.
// A NAT gateway links to its subnet.
// That link relation is uses.
// Discover skips a NAT gateway in the deleted state.
// A VPC stores its DNS attributes and its flow logs.
// A route table stores its routes.
// A security group stores its ingress rules and its egress rules.
// A count key records the number of flow logs, routes, or rules.
// The count key is 0 when there is none.
// A missing count key means that discovery did not read the value.
// The numbered keys sort in a fixed order.
// A change in the API order does not make a new inventory version.
// The managed status is unknown.
// A later step reads the repository and sets the managed status.
// Discover makes no write call.
func Discover(ctx context.Context, sess *awsread.Session) (inventory.Inventory, error) {
	if sess == nil {
		return inventory.Inventory{}, fmt.Errorf("discover network: %w", ErrNilSession)
	}
	if ctx == nil {
		return inventory.Inventory{}, fmt.Errorf("discover network: %w", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return inventory.Inventory{}, fmt.Errorf("discover network: %w", err)
	}
	caller, err := sess.Caller(ctx)
	if err != nil {
		return inventory.Inventory{}, fmt.Errorf("discover network: %w", err)
	}
	inv, err := collect(ctx, ec2.NewFromConfig(sess.Config()), caller)
	if err != nil {
		return inventory.Inventory{}, fmt.Errorf("discover network: %w", err)
	}
	return inv, nil
}

// collect reads each network resource type.
// A failed read returns an error and an empty inventory.
func collect(ctx context.Context, client api, caller awsread.Caller) (inventory.Inventory, error) {
	vpcs, err := readVpcs(ctx, client, caller.AccountID, caller.Region)
	if err != nil {
		return inventory.Inventory{}, err
	}
	if err := readVpcDNS(ctx, client, vpcs); err != nil {
		return inventory.Inventory{}, err
	}
	flowLogs, err := readFlowLogs(ctx, client)
	if err != nil {
		return inventory.Inventory{}, err
	}
	addFlowLogs(vpcs, flowLogs)
	subnets, err := readSubnets(ctx, client, caller.AccountID, caller.Region)
	if err != nil {
		return inventory.Inventory{}, err
	}
	routeTables, err := readRouteTables(ctx, client, caller.AccountID, caller.Region)
	if err != nil {
		return inventory.Inventory{}, err
	}
	gateways, err := readInternetGateways(ctx, client, caller.AccountID, caller.Region)
	if err != nil {
		return inventory.Inventory{}, err
	}
	natGateways, err := readNatGateways(ctx, client, caller.AccountID, caller.Region)
	if err != nil {
		return inventory.Inventory{}, err
	}
	groups, err := readSecurityGroups(ctx, client, caller.AccountID, caller.Region)
	if err != nil {
		return inventory.Inventory{}, err
	}

	resources := make([]inventory.Resource, 0, len(vpcs)+len(subnets)+len(routeTables)+len(gateways)+len(natGateways)+len(groups))
	resources = append(resources, vpcs...)
	resources = append(resources, subnets...)
	resources = append(resources, routeTables...)
	resources = append(resources, gateways...)
	resources = append(resources, natGateways...)
	resources = append(resources, groups...)
	return inventory.Inventory{Resources: resources}, nil
}

// readVpcs reads every VPC page.
func readVpcs(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	paginator := ec2.NewDescribeVpcsPaginator(client, &ec2.DescribeVpcsInput{})
	var resources []inventory.Resource
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe vpcs: %w", err)
		}
		for _, item := range page.Vpcs {
			res, ok := vpcResource(item, account, region)
			if !ok {
				continue
			}
			resources = append(resources, res)
		}
	}
	return resources, nil
}

// readVpcDNS reads the DNS host names and the DNS support attributes of each VPC.
// A value that the API does not send is not stored.
func readVpcDNS(ctx context.Context, client api, vpcs []inventory.Resource) error {
	for i := range vpcs {
		for _, attr := range dnsAttributes {
			out, err := client.DescribeVpcAttribute(ctx, &ec2.DescribeVpcAttributeInput{
				VpcId:     aws.String(vpcs[i].ID),
				Attribute: attr.name,
			})
			if err != nil {
				return fmt.Errorf("describe vpc attribute %s for %s: %w", attr.name, vpcs[i].ID, err)
			}
			if value := attr.pick(out); value != nil {
				vpcs[i].Attributes = addBool(vpcs[i].Attributes, attr.key, value.Value)
			}
		}
	}
	return nil
}

// readFlowLogs reads every flow log page.
// The result maps a resource ID to its flow logs.
// A flow log for a subnet or a network interface is in the map, but no VPC uses it.
func readFlowLogs(ctx context.Context, client api) (map[string][]ec2types.FlowLog, error) {
	paginator := ec2.NewDescribeFlowLogsPaginator(client, &ec2.DescribeFlowLogsInput{})
	out := map[string][]ec2types.FlowLog{}
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe flow logs: %w", err)
		}
		for _, item := range page.FlowLogs {
			id := aws.ToString(item.ResourceId)
			if id == "" {
				continue
			}
			out[id] = append(out[id], item)
		}
	}
	return out, nil
}

// addFlowLogs stores the flow logs of each VPC.
// The flow logs sort by flow log ID.
func addFlowLogs(vpcs []inventory.Resource, flowLogs map[string][]ec2types.FlowLog) {
	for i := range vpcs {
		logs := slices.Clone(flowLogs[vpcs[i].ID])
		slices.SortFunc(logs, func(a, b ec2types.FlowLog) int {
			return cmp.Compare(aws.ToString(a.FlowLogId), aws.ToString(b.FlowLogId))
		})
		attrs := addString(vpcs[i].Attributes, "flow_log_count", strconv.Itoa(len(logs)))
		for n, item := range logs {
			prefix := "flow_log_" + strconv.Itoa(n+1) + "_"
			attrs = addString(attrs, prefix+"id", aws.ToString(item.FlowLogId))
			attrs = addString(attrs, prefix+"status", aws.ToString(item.FlowLogStatus))
			attrs = addString(attrs, prefix+"deliver_status", aws.ToString(item.DeliverLogsStatus))
			attrs = addString(attrs, prefix+"destination_type", string(item.LogDestinationType))
			attrs = addString(attrs, prefix+"traffic_type", string(item.TrafficType))
		}
		vpcs[i].Attributes = attrs
	}
}

// readSubnets reads every subnet page.
func readSubnets(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	paginator := ec2.NewDescribeSubnetsPaginator(client, &ec2.DescribeSubnetsInput{})
	var resources []inventory.Resource
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe subnets: %w", err)
		}
		for _, item := range page.Subnets {
			res, ok := subnetResource(item, account, region)
			if !ok {
				continue
			}
			resources = append(resources, res)
		}
	}
	return resources, nil
}

// readRouteTables reads every route table page.
func readRouteTables(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	paginator := ec2.NewDescribeRouteTablesPaginator(client, &ec2.DescribeRouteTablesInput{})
	var resources []inventory.Resource
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe route tables: %w", err)
		}
		for _, item := range page.RouteTables {
			res, ok := routeTableResource(item, account, region)
			if !ok {
				continue
			}
			resources = append(resources, res)
		}
	}
	return resources, nil
}

// readInternetGateways reads every internet gateway page.
func readInternetGateways(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	paginator := ec2.NewDescribeInternetGatewaysPaginator(client, &ec2.DescribeInternetGatewaysInput{})
	var resources []inventory.Resource
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe internet gateways: %w", err)
		}
		for _, item := range page.InternetGateways {
			res, ok := internetGatewayResource(item, account, region)
			if !ok {
				continue
			}
			resources = append(resources, res)
		}
	}
	return resources, nil
}

// readNatGateways reads every NAT gateway page.
func readNatGateways(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	paginator := ec2.NewDescribeNatGatewaysPaginator(client, &ec2.DescribeNatGatewaysInput{})
	var resources []inventory.Resource
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe nat gateways: %w", err)
		}
		for _, item := range page.NatGateways {
			res, ok := natGatewayResource(item, account, region)
			if !ok {
				continue
			}
			resources = append(resources, res)
		}
	}
	return resources, nil
}

// readSecurityGroups reads every security group page.
func readSecurityGroups(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	paginator := ec2.NewDescribeSecurityGroupsPaginator(client, &ec2.DescribeSecurityGroupsInput{})
	var resources []inventory.Resource
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("describe security groups: %w", err)
		}
		for _, item := range page.SecurityGroups {
			res, ok := securityGroupResource(item, account, region)
			if !ok {
				continue
			}
			resources = append(resources, res)
		}
	}
	return resources, nil
}

func vpcResource(item ec2types.Vpc, account, region string) (inventory.Resource, bool) {
	id := aws.ToString(item.VpcId)
	if id == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeVPC, id, "", account, region, "vpc")
	res.Tags = tagMap(item.Tags)
	res.Attributes = vpcAttributes(item)
	return res, true
}

func subnetResource(item ec2types.Subnet, account, region string) (inventory.Resource, bool) {
	id := aws.ToString(item.SubnetId)
	if id == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeSubnet, id, aws.ToString(item.SubnetArn), account, region, "subnet")
	res.Tags = tagMap(item.Tags)
	res.Attributes = subnetAttributes(item)
	res.Links = appendLink(nil, RelationMemberOf, TypeVPC, aws.ToString(item.VpcId))
	return res, true
}

func routeTableResource(item ec2types.RouteTable, account, region string) (inventory.Resource, bool) {
	id := aws.ToString(item.RouteTableId)
	if id == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeRouteTable, id, "", account, region, "route-table")
	res.Tags = tagMap(item.Tags)
	res.Attributes = routeTableAttributes(item)
	res.Links = appendLink(nil, RelationMemberOf, TypeVPC, aws.ToString(item.VpcId))
	for _, assoc := range item.Associations {
		res.Links = appendLink(res.Links, RelationUses, TypeSubnet, aws.ToString(assoc.SubnetId))
	}
	return res, true
}

func internetGatewayResource(item ec2types.InternetGateway, account, region string) (inventory.Resource, bool) {
	id := aws.ToString(item.InternetGatewayId)
	if id == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeInternetGateway, id, "", account, region, "internet-gateway")
	res.Tags = tagMap(item.Tags)
	var attrs map[string]string
	attrs = addString(attrs, "owner_id", aws.ToString(item.OwnerId))
	res.Attributes = attrs
	for _, attachment := range item.Attachments {
		res.Links = appendLink(res.Links, RelationMemberOf, TypeVPC, aws.ToString(attachment.VpcId))
	}
	return res, true
}

func natGatewayResource(item ec2types.NatGateway, account, region string) (inventory.Resource, bool) {
	id := aws.ToString(item.NatGatewayId)
	if id == "" {
		return inventory.Resource{}, false
	}
	if item.State == ec2types.NatGatewayStateDeleted {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeNATGateway, id, "", account, region, "natgateway")
	res.Tags = tagMap(item.Tags)
	var attrs map[string]string
	for _, address := range item.NatGatewayAddresses {
		if aws.ToBool(address.IsPrimary) || len(item.NatGatewayAddresses) == 1 {
			attrs = addString(attrs, "allocation_id", aws.ToString(address.AllocationId))
			break
		}
	}
	attrs = addString(attrs, "connectivity_type", string(item.ConnectivityType))
	attrs = addString(attrs, "state", string(item.State))
	res.Attributes = attrs
	res.Links = appendLink(nil, RelationMemberOf, TypeVPC, aws.ToString(item.VpcId))
	res.Links = appendLink(res.Links, RelationUses, TypeSubnet, aws.ToString(item.SubnetId))
	return res, true
}

func securityGroupResource(item ec2types.SecurityGroup, account, region string) (inventory.Resource, bool) {
	id := aws.ToString(item.GroupId)
	if id == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeSecurityGroup, id, aws.ToString(item.SecurityGroupArn), account, region, "security-group")
	res.Tags = tagMap(item.Tags)
	var attrs map[string]string
	attrs = addString(attrs, "description", aws.ToString(item.Description))
	attrs = addString(attrs, "group_name", aws.ToString(item.GroupName))
	attrs = addString(attrs, "owner_id", aws.ToString(item.OwnerId))
	attrs = addRules(attrs, "ingress_rule_count", "ingress", "source", item.IpPermissions)
	attrs = addRules(attrs, "egress_rule_count", "egress", "destination", item.IpPermissionsEgress)
	res.Attributes = attrs
	res.Links = appendLink(nil, RelationMemberOf, TypeVPC, aws.ToString(item.VpcId))
	return res, true
}

// rule is one security group rule for one peer.
// The peer is an IPv4 CIDR, an IPv6 CIDR, a prefix list ID, or a security group ID.
// A port is nil when the API sends no port.
type rule struct {
	protocol string
	from     *int32
	to       *int32
	peer     string
}

// addRules stores one numbered entry for each peer of each permission.
// The keys are countKey and <prefix>_N_protocol, _from_port, _to_port, and _<peerKey>.
// The entries sort by protocol, from port, to port, then peer.
// A port sorts as a number, and a missing port sorts first.
func addRules(attrs map[string]string, countKey, prefix, peerKey string, permissions []ec2types.IpPermission) map[string]string {
	var rules []rule
	for _, perm := range permissions {
		var peers []string
		for _, r := range perm.IpRanges {
			peers = append(peers, aws.ToString(r.CidrIp))
		}
		for _, r := range perm.Ipv6Ranges {
			peers = append(peers, aws.ToString(r.CidrIpv6))
		}
		for _, r := range perm.PrefixListIds {
			peers = append(peers, aws.ToString(r.PrefixListId))
		}
		for _, r := range perm.UserIdGroupPairs {
			peers = append(peers, aws.ToString(r.GroupId))
		}
		for _, peer := range peers {
			if peer == "" {
				continue
			}
			rules = append(rules, rule{protocol: aws.ToString(perm.IpProtocol), from: perm.FromPort, to: perm.ToPort, peer: peer})
		}
	}
	slices.SortFunc(rules, func(a, b rule) int {
		return cmp.Or(
			cmp.Compare(a.protocol, b.protocol),
			comparePort(a.from, b.from),
			comparePort(a.to, b.to),
			cmp.Compare(a.peer, b.peer),
		)
	})
	attrs = addString(attrs, countKey, strconv.Itoa(len(rules)))
	for n, r := range rules {
		key := prefix + "_" + strconv.Itoa(n+1) + "_"
		attrs = addString(attrs, key+"protocol", r.protocol)
		attrs = addString(attrs, key+"from_port", portText(r.from))
		attrs = addString(attrs, key+"to_port", portText(r.to))
		attrs = addString(attrs, key+peerKey, r.peer)
	}
	return attrs
}

// comparePort orders two ports.
// A nil port sorts before a set port.
func comparePort(a, b *int32) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Compare(*a, *b)
}

func portText(port *int32) string {
	if port == nil {
		return ""
	}
	return strconv.Itoa(int(*port))
}

// route is one route in a route table.
type route struct {
	destination string
	target      string
	state       string
}

// addRoutes stores one numbered entry for each route.
// The keys are route_count and route_N_destination, route_N_target, and route_N_state.
// The destination is an IPv4 CIDR, an IPv6 CIDR, or a prefix list ID.
// The target is the first ID or ARN that the route sets, in routeTarget order.
// A route with no destination is not stored.
// The entries sort by destination, then target.
func addRoutes(attrs map[string]string, items []ec2types.Route) map[string]string {
	var routes []route
	for _, item := range items {
		destination := cmp.Or(
			aws.ToString(item.DestinationCidrBlock),
			aws.ToString(item.DestinationIpv6CidrBlock),
			aws.ToString(item.DestinationPrefixListId),
		)
		if destination == "" {
			continue
		}
		routes = append(routes, route{destination: destination, target: routeTarget(item), state: string(item.State)})
	}
	slices.SortFunc(routes, func(a, b route) int {
		return cmp.Or(cmp.Compare(a.destination, b.destination), cmp.Compare(a.target, b.target))
	})
	attrs = addString(attrs, "route_count", strconv.Itoa(len(routes)))
	for n, r := range routes {
		key := "route_" + strconv.Itoa(n+1) + "_"
		attrs = addString(attrs, key+"destination", r.destination)
		attrs = addString(attrs, key+"target", r.target)
		attrs = addString(attrs, key+"state", r.state)
	}
	return attrs
}

// routeTarget returns the first target that the route sets.
// A route to an instance also sets the network interface.
// The instance ID comes before the network interface ID.
// The gateway ID is an internet gateway, a virtual private gateway, or the text local.
func routeTarget(item ec2types.Route) string {
	return cmp.Or(
		aws.ToString(item.GatewayId),
		aws.ToString(item.EgressOnlyInternetGatewayId),
		aws.ToString(item.NatGatewayId),
		aws.ToString(item.TransitGatewayId),
		aws.ToString(item.VpcPeeringConnectionId),
		aws.ToString(item.LocalGatewayId),
		aws.ToString(item.CarrierGatewayId),
		aws.ToString(item.CoreNetworkArn),
		aws.ToString(item.OdbNetworkArn),
		aws.ToString(item.InstanceId),
		aws.ToString(item.NetworkInterfaceId),
	)
}

func baseResource(resType, id, apiARN, account, region, arnKind string) inventory.Resource {
	return inventory.Resource{
		Type:    resType,
		ID:      id,
		ARN:     ec2ARN(apiARN, region, account, arnKind, id),
		Account: account,
		Region:  region,
		Managed: inventory.StatusUnknown,
	}
}

func vpcAttributes(item ec2types.Vpc) map[string]string {
	var attrs map[string]string
	attrs = addString(attrs, "cidr_block", aws.ToString(item.CidrBlock))
	attrs = addString(attrs, "dhcp_options_id", aws.ToString(item.DhcpOptionsId))
	attrs = addString(attrs, "instance_tenancy", string(item.InstanceTenancy))
	attrs = addBool(attrs, "is_default", item.IsDefault)
	attrs = addString(attrs, "owner_id", aws.ToString(item.OwnerId))
	attrs = addString(attrs, "state", string(item.State))
	return attrs
}

func subnetAttributes(item ec2types.Subnet) map[string]string {
	var attrs map[string]string
	attrs = addString(attrs, "availability_zone", aws.ToString(item.AvailabilityZone))
	attrs = addString(attrs, "availability_zone_id", aws.ToString(item.AvailabilityZoneId))
	attrs = addString(attrs, "cidr_block", aws.ToString(item.CidrBlock))
	attrs = addBool(attrs, "default_for_az", item.DefaultForAz)
	attrs = addBool(attrs, "map_public_ip_on_launch", item.MapPublicIpOnLaunch)
	attrs = addString(attrs, "owner_id", aws.ToString(item.OwnerId))
	attrs = addString(attrs, "state", string(item.State))
	return attrs
}

func routeTableAttributes(item ec2types.RouteTable) map[string]string {
	var attrs map[string]string
	attrs = addString(attrs, "main", routeTableMain(item))
	attrs = addString(attrs, "owner_id", aws.ToString(item.OwnerId))
	attrs = addRoutes(attrs, item.Routes)
	return attrs
}

// routeTableMain reports the main route table flag.
// The result is true when any association is the main association.
// The result is false when an association sets the flag and none of them are main.
// The result is empty when no association sets the flag.
func routeTableMain(item ec2types.RouteTable) string {
	saw := false
	for _, assoc := range item.Associations {
		if assoc.Main == nil {
			continue
		}
		saw = true
		if *assoc.Main {
			return "true"
		}
	}
	if !saw {
		return ""
	}
	return "false"
}

func tagMap(tags []ec2types.Tag) map[string]string {
	var out map[string]string
	for _, tag := range tags {
		key := aws.ToString(tag.Key)
		if key == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[key] = aws.ToString(tag.Value)
	}
	return out
}

func addString(attrs map[string]string, key, value string) map[string]string {
	if value == "" {
		return attrs
	}
	if attrs == nil {
		attrs = make(map[string]string)
	}
	attrs[key] = value
	return attrs
}

func addBool(attrs map[string]string, key string, value *bool) map[string]string {
	if value == nil {
		return attrs
	}
	text := "false"
	if *value {
		text = "true"
	}
	return addString(attrs, key, text)
}

func appendLink(links []inventory.Link, relation, targetType, targetID string) []inventory.Link {
	if targetID == "" {
		return links
	}
	return append(links, inventory.Link{
		Relation:   relation,
		TargetType: targetType,
		TargetID:   targetID,
	})
}

// ec2ARN returns the API ARN when the API sent one.
// ec2ARN builds an ARN in the aws partition when the API sent none.
func ec2ARN(apiARN, region, account, kind, id string) string {
	if apiARN != "" {
		return apiARN
	}
	return "arn:aws:ec2:" + region + ":" + account + ":" + kind + "/" + id
}
