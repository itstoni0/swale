//go:build emulator

package ecs

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	awsecs "github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	emulatorAccount = "000000000000"
	envValueLive    = "env-value-swale-32-do-not-keep"
	secretARNLive   = "arn:aws:secretsmanager:us-east-1:000000000000:secret:swale-32-AbCdEf"
)

// TestEmulatorDiscoversECS creates one cluster and one service.
// Discovery then reads them.
// The task definition holds an environment value.
// That value does not appear in the inventory JSON.
func TestEmulatorDiscoversECS(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cfg := loadConfig(t)
	rawEC2 := ec2.NewFromConfig(cfg)
	rawECS := awsecs.NewFromConfig(cfg)
	subnetID := createSubnet(t, ctx, rawEC2)

	const (
		cluster = "swale-ecs"
		family  = "swale-web"
		service = "swale-web"
	)
	deleteService(ctx, rawECS, cluster, service)
	deregister(ctx, rawECS, family)
	deleteCluster(ctx, rawECS, cluster)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		deleteService(clean, rawECS, cluster, service)
		deregister(clean, rawECS, family)
		deleteCluster(clean, rawECS, cluster)
	})

	// The cluster turns off Container Insights. The ecs cluster module turns it on by default.
	if _, err := rawECS.CreateCluster(ctx, &awsecs.CreateClusterInput{
		ClusterName: aws.String(cluster),
		Settings: []ecstypes.ClusterSetting{{
			Name:  ecstypes.ClusterSettingNameContainerInsights,
			Value: aws.String("disabled"),
		}},
	}); err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	registered, err := rawECS.RegisterTaskDefinition(ctx, &awsecs.RegisterTaskDefinitionInput{
		Family:                  aws.String(family),
		NetworkMode:             ecstypes.NetworkModeAwsvpc,
		ExecutionRoleArn:        aws.String("arn:aws:iam::000000000000:role/swale-exec"),
		RequiresCompatibilities: []ecstypes.Compatibility{ecstypes.CompatibilityFargate},
		Cpu:                     aws.String("256"),
		Memory:                  aws.String("512"),
		ContainerDefinitions: []ecstypes.ContainerDefinition{{
			Name:      aws.String("app"),
			Image:     aws.String("public.ecr.aws/docker/library/nginx:stable"),
			Essential: aws.Bool(true),
			// Fargate does not allow a privileged container.
			Privileged:             aws.Bool(false),
			ReadonlyRootFilesystem: aws.Bool(true),
			Environment: []ecstypes.KeyValuePair{{
				Name:  aws.String("DB_PASSWORD"),
				Value: aws.String(envValueLive),
			}},
			Secrets: []ecstypes.Secret{{
				Name:      aws.String("API_TOKEN"),
				ValueFrom: aws.String(secretARNLive),
			}},
		}},
	})
	if err != nil {
		t.Fatalf("register task definition: %v", err)
	}
	taskARN := aws.ToString(registered.TaskDefinition.TaskDefinitionArn)
	if _, err := rawECS.CreateService(ctx, &awsecs.CreateServiceInput{
		Cluster:        aws.String(cluster),
		ServiceName:    aws.String(service),
		TaskDefinition: aws.String(taskARN),
		DesiredCount:   aws.Int32(1),
		LaunchType:     ecstypes.LaunchTypeFargate,
		// The ecs service module uses 66 by default. AWS uses 100.
		DeploymentConfiguration: &ecstypes.DeploymentConfiguration{
			MinimumHealthyPercent: aws.Int32(50),
			MaximumPercent:        aws.Int32(150),
		},
		NetworkConfiguration: &ecstypes.NetworkConfiguration{
			AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
				Subnets:        []string{subnetID},
				AssignPublicIp: ecstypes.AssignPublicIpEnabled,
			},
		},
	}); err != nil {
		t.Fatalf("create service: %v", err)
	}

	sess, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := Discover(ctx, sess)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	foundCluster := resourceByID(t, got, cluster)
	if foundCluster.Type != TypeCluster || foundCluster.Account != emulatorAccount || foundCluster.Managed != inventory.StatusUnknown {
		t.Fatalf("cluster %#v", foundCluster)
	}
	if foundCluster.Attributes["container_insights"] != "disabled" || foundCluster.Attributes["configuration"] != "{}" {
		t.Fatalf("cluster settings %#v", foundCluster.Attributes)
	}
	foundService := resourceByID(t, got, cluster+"/"+service)
	if foundService.Type != TypeService {
		t.Fatalf("service %#v", foundService)
	}
	if foundService.Attributes["enable_ecs_managed_tags"] != "false" ||
		foundService.Attributes["deployment_minimum_healthy_percent"] != "50" ||
		foundService.Attributes["deployment_maximum_percent"] != "150" {
		t.Fatalf("service settings %#v", foundService.Attributes)
	}
	if !hasLink(foundService, network.RelationUses, network.TypeSubnet, subnetID) {
		t.Fatalf("service links %#v", foundService.Links)
	}
	taskID := family + ":" + strconv.FormatInt(int64(registered.TaskDefinition.Revision), 10)
	foundTask := resourceByID(t, got, taskID)
	if foundTask.Type != TypeTaskDefinition {
		t.Fatalf("task definition %#v", foundTask)
	}
	if foundTask.Attributes["container_1_privileged"] != "false" || foundTask.Attributes["container_1_readonly_root_filesystem"] != "true" {
		t.Fatalf("task definition container settings %#v", foundTask.Attributes)
	}
	text := inventoryJSON(t, got)
	if strings.Contains(text, envValueLive) || strings.Contains(text, secretARNLive) {
		t.Fatalf("inventory JSON contains a secret value\n%s", text)
	}
	if !strings.Contains(text, "DB_PASSWORD") || !strings.Contains(text, inventory.Redacted) {
		t.Fatalf("inventory JSON does not keep the variable name\n%s", text)
	}
}

func createSubnet(t *testing.T, ctx context.Context, client *ec2.Client) string {
	t.Helper()
	vpc, err := client.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: aws.String("10.32.0.0/16")})
	if err != nil {
		t.Fatalf("create vpc: %v", err)
	}
	vpcID := aws.ToString(vpc.Vpc.VpcId)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteVpc(clean, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)})
	})
	subnet, err := client.CreateSubnet(ctx, &ec2.CreateSubnetInput{
		VpcId:            aws.String(vpcID),
		CidrBlock:        aws.String("10.32.1.0/24"),
		AvailabilityZone: aws.String(os.Getenv("AWS_REGION") + "a"),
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

func deleteService(ctx context.Context, client *awsecs.Client, cluster, service string) {
	_, _ = client.DeleteService(ctx, &awsecs.DeleteServiceInput{
		Cluster: aws.String(cluster),
		Service: aws.String(service),
		Force:   aws.Bool(true),
	})
}

func deregister(ctx context.Context, client *awsecs.Client, family string) {
	listed, err := client.ListTaskDefinitions(ctx, &awsecs.ListTaskDefinitionsInput{FamilyPrefix: aws.String(family)})
	if err != nil {
		return
	}
	for _, arn := range listed.TaskDefinitionArns {
		_, _ = client.DeregisterTaskDefinition(ctx, &awsecs.DeregisterTaskDefinitionInput{TaskDefinition: aws.String(arn)})
	}
}

func deleteCluster(ctx context.Context, client *awsecs.Client, cluster string) {
	_, _ = client.DeleteCluster(ctx, &awsecs.DeleteClusterInput{Cluster: aws.String(cluster)})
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
