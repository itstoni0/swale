//go:build emulator

package alb

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

// TestEmulatorDiscoversLoadBalancer creates one application load balancer.
// Discovery then reads that load balancer.
// The load balancer links to its VPC and to its subnets.
// Discovery reads the invalid header drop attribute and the listener default action.
func TestEmulatorDiscoversLoadBalancer(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cfg := loadConfig(t)
	rawEC2 := ec2.NewFromConfig(cfg)
	rawELB := elbv2.NewFromConfig(cfg)
	vpcID, subnetA, subnetB := createNetwork(t, ctx, rawEC2)

	const name = "swale-alb"
	group, err := rawELB.CreateTargetGroup(ctx, &elbv2.CreateTargetGroupInput{
		Name:       aws.String("swale-alb-tg"),
		Protocol:   elbv2types.ProtocolEnumHttp,
		Port:       aws.Int32(80),
		VpcId:      aws.String(vpcID),
		TargetType: elbv2types.TargetTypeEnumIp,
	})
	if err != nil {
		t.Fatalf("create target group: %v", err)
	}
	groupARN := aws.ToString(group.TargetGroups[0].TargetGroupArn)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = rawELB.DeleteTargetGroup(clean, &elbv2.DeleteTargetGroupInput{TargetGroupArn: aws.String(groupARN)})
	})

	created, err := rawELB.CreateLoadBalancer(ctx, &elbv2.CreateLoadBalancerInput{
		Name:    aws.String(name),
		Subnets: []string{subnetA, subnetB},
		Scheme:  elbv2types.LoadBalancerSchemeEnumInternal,
		Type:    elbv2types.LoadBalancerTypeEnumApplication,
	})
	if err != nil {
		t.Fatalf("create load balancer: %v", err)
	}
	lbARN := aws.ToString(created.LoadBalancers[0].LoadBalancerArn)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = rawELB.DeleteLoadBalancer(clean, &elbv2.DeleteLoadBalancerInput{LoadBalancerArn: aws.String(lbARN)})
	})
	if _, err := rawELB.ModifyLoadBalancerAttributes(ctx, &elbv2.ModifyLoadBalancerAttributesInput{
		LoadBalancerArn: aws.String(lbARN),
		Attributes: []elbv2types.LoadBalancerAttribute{{
			Key:   aws.String("routing.http.drop_invalid_header_fields.enabled"),
			Value: aws.String("true"),
		}},
	}); err != nil {
		t.Fatalf("modify load balancer attributes: %v", err)
	}
	listener, err := rawELB.CreateListener(ctx, &elbv2.CreateListenerInput{
		LoadBalancerArn: aws.String(lbARN),
		Protocol:        elbv2types.ProtocolEnumHttp,
		Port:            aws.Int32(80),
		DefaultActions: []elbv2types.Action{{
			Type:           elbv2types.ActionTypeEnumForward,
			TargetGroupArn: aws.String(groupARN),
		}},
	})
	if err != nil {
		t.Fatalf("create listener: %v", err)
	}
	listenerARN := aws.ToString(listener.Listeners[0].ListenerArn)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = rawELB.DeleteListener(clean, &elbv2.DeleteListenerInput{ListenerArn: aws.String(listenerARN)})
	})

	sess, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := Discover(ctx, sess)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	lb := foundResource(t, got, name)
	if lb.Type != TypeLoadBalancer || lb.Account != "000000000000" || lb.Managed != inventory.StatusUnknown {
		t.Fatalf("load balancer %#v", lb)
	}
	if !hasLink(lb, network.RelationMemberOf, network.TypeVPC, vpcID) {
		t.Fatalf("load balancer has no VPC link: %#v", lb.Links)
	}
	if !hasLink(lb, network.RelationUses, network.TypeSubnet, subnetA) || !hasLink(lb, network.RelationUses, network.TypeSubnet, subnetB) {
		t.Fatalf("load balancer subnet links %#v", lb.Links)
	}
	if lb.Attributes["drop_invalid_header_fields"] != "true" {
		t.Fatalf("load balancer attributes %#v", lb.Attributes)
	}
	foundListener := foundResource(t, got, listenerARN)
	if foundListener.Attributes["default_action_count"] != "1" || foundListener.Attributes["default_action_1_type"] != "forward" {
		t.Fatalf("listener attributes %#v", foundListener.Attributes)
	}
	if !hasLink(foundListener, network.RelationMemberOf, network.TypeVPC, vpcID) {
		t.Fatalf("listener links %#v", foundListener.Links)
	}
	foundGroup := foundResource(t, got, "swale-alb-tg")
	if !hasLink(foundGroup, network.RelationMemberOf, network.TypeVPC, vpcID) {
		t.Fatalf("target group links %#v", foundGroup.Links)
	}
}

func createNetwork(t *testing.T, ctx context.Context, client *ec2.Client) (string, string, string) {
	t.Helper()
	region := os.Getenv("AWS_REGION")
	vpc, err := client.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: aws.String("10.33.0.0/16")})
	if err != nil {
		t.Fatalf("create vpc: %v", err)
	}
	vpcID := aws.ToString(vpc.Vpc.VpcId)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteVpc(clean, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)})
	})
	subnetA := createSubnet(t, ctx, client, vpcID, "10.33.1.0/24", region+"a")
	subnetB := createSubnet(t, ctx, client, vpcID, "10.33.2.0/24", region+"b")
	return vpcID, subnetA, subnetB
}

func createSubnet(t *testing.T, ctx context.Context, client *ec2.Client, vpcID, cidr, zone string) string {
	t.Helper()
	subnet, err := client.CreateSubnet(ctx, &ec2.CreateSubnetInput{
		VpcId:            aws.String(vpcID),
		CidrBlock:        aws.String(cidr),
		AvailabilityZone: aws.String(zone),
	})
	if err != nil {
		t.Fatalf("create subnet: %v", err)
	}
	subnetID := aws.ToString(subnet.Subnet.SubnetId)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteSubnet(clean, &ec2.DeleteSubnetInput{SubnetId: aws.String(subnetID)})
	})
	return subnetID
}

func foundResource(t *testing.T, resources []inventory.Resource, id string) inventory.Resource {
	t.Helper()
	for _, res := range resources {
		if res.ID == id {
			return res
		}
	}
	names := make([]string, 0, len(resources))
	for _, res := range resources {
		names = append(names, res.ID)
	}
	t.Fatalf("resource %s is missing in %v", id, names)
	return inventory.Resource{}
}

func hasLink(res inventory.Resource, relation, targetType, targetID string) bool {
	for _, link := range res.Links {
		if link.Relation == relation && link.TargetType == targetType && link.TargetID == targetID {
			return true
		}
	}
	return false
}

func requireEmulatorEnv(t *testing.T) {
	t.Helper()
	if os.Getenv("AWS_ENDPOINT_URL") == "" || os.Getenv("AWS_REGION") == "" || os.Getenv("AWS_CA_BUNDLE") == "" {
		t.Fatal("emulator environment is incomplete")
	}
}

func loadConfig(t *testing.T) aws.Config {
	t.Helper()
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg
}
