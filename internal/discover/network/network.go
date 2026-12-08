// Package network discovers VPCs, subnets, route tables, internet gateways, NAT gateways, and security groups.
// The package calls EC2 through an awsread session.
// The read-only check on that session refuses a write.
// Discover reads one account and one Region.
// Discover returns inventory values.
// Discover does not store the resources.
package network

import (
	"context"
	"errors"
	"fmt"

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
	res.Attributes = attrs
	res.Links = appendLink(nil, RelationMemberOf, TypeVPC, aws.ToString(item.VpcId))
	return res, true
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
