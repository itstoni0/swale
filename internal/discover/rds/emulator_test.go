//go:build emulator

package rds

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	awsrds "github.com/aws/aws-sdk-go-v2/service/rds"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

const masterPasswordLive = "rds-master-password-swale-32"

// TestEmulatorDiscoversDBInstance creates one DB instance.
// Discovery then reads that DB instance.
// The master password does not appear in the inventory JSON.
// Discovery reads the minor version upgrade setting and the IAM authentication setting.
func TestEmulatorDiscoversDBInstance(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	cfg := loadConfig(t)
	rawEC2 := ec2.NewFromConfig(cfg)
	rawRDS := awsrds.NewFromConfig(cfg)
	vpcID, subnetA, subnetB := createNetwork(t, ctx, rawEC2)

	const (
		group = "swale-db-subnets"
		name  = "swale-db"
	)
	_, _ = rawRDS.DeleteDBInstance(ctx, &awsrds.DeleteDBInstanceInput{
		DBInstanceIdentifier: aws.String(name),
		SkipFinalSnapshot:    aws.Bool(true),
	})
	_, _ = rawRDS.DeleteDBSubnetGroup(ctx, &awsrds.DeleteDBSubnetGroupInput{DBSubnetGroupName: aws.String(group)})
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = rawRDS.DeleteDBInstance(clean, &awsrds.DeleteDBInstanceInput{
			DBInstanceIdentifier: aws.String(name),
			SkipFinalSnapshot:    aws.Bool(true),
		})
		_, _ = rawRDS.DeleteDBSubnetGroup(clean, &awsrds.DeleteDBSubnetGroupInput{DBSubnetGroupName: aws.String(group)})
	})

	if _, err := rawRDS.CreateDBSubnetGroup(ctx, &awsrds.CreateDBSubnetGroupInput{
		DBSubnetGroupName:        aws.String(group),
		DBSubnetGroupDescription: aws.String("swale"),
		SubnetIds:                []string{subnetA, subnetB},
	}); err != nil {
		t.Fatalf("create subnet group: %v", err)
	}
	if _, err := rawRDS.CreateDBInstance(ctx, &awsrds.CreateDBInstanceInput{
		DBInstanceIdentifier:            aws.String(name),
		DBInstanceClass:                 aws.String("db.t3.micro"),
		Engine:                          aws.String("postgres"),
		MasterUsername:                  aws.String("swale"),
		MasterUserPassword:              aws.String(masterPasswordLive),
		AllocatedStorage:                aws.Int32(20),
		DBSubnetGroupName:               aws.String(group),
		PubliclyAccessible:              aws.Bool(false),
		AutoMinorVersionUpgrade:         aws.Bool(false),
		EnableIAMDatabaseAuthentication: aws.Bool(true),
	}); err != nil {
		t.Fatalf("create db instance: %v", err)
	}

	sess, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := Discover(ctx, sess)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	db := resourceByID(t, got, name)
	if db.Type != TypeDBInstance || db.Account != "000000000000" || db.Managed != inventory.StatusUnknown {
		t.Fatalf("db instance %#v", db)
	}
	if db.Attributes["auto_minor_version_upgrade"] != "false" || db.Attributes["iam_database_authentication_enabled"] != "true" || db.Attributes["copy_tags_to_snapshot"] != "false" {
		t.Fatalf("db instance attributes %#v", db.Attributes)
	}
	if !hasLink(db, network.RelationMemberOf, network.TypeVPC, vpcID) {
		t.Fatalf("db instance has no VPC link: %#v", db.Links)
	}
	if !hasLink(db, network.RelationUses, network.TypeSubnet, subnetA) || !hasLink(db, network.RelationUses, network.TypeSubnet, subnetB) {
		t.Fatalf("db instance subnet links %#v", db.Links)
	}
	if !hasLink(db, network.RelationUses, TypeDBSubnetGroup, group) {
		t.Fatalf("db instance subnet group link %#v", db.Links)
	}
	groupRes := resourceByID(t, got, group)
	if groupRes.Type != TypeDBSubnetGroup || !hasLink(groupRes, network.RelationMemberOf, network.TypeVPC, vpcID) {
		t.Fatalf("subnet group %#v", groupRes)
	}
	var buf strings.Builder
	if err := inventory.Encode(&buf, inventory.Inventory{Resources: got}); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(buf.String(), masterPasswordLive) {
		t.Fatal("inventory JSON contains the master password")
	}
}

func createNetwork(t *testing.T, ctx context.Context, client *ec2.Client) (string, string, string) {
	t.Helper()
	region := os.Getenv("AWS_REGION")
	vpc, err := client.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: aws.String("10.34.0.0/16")})
	if err != nil {
		t.Fatalf("create vpc: %v", err)
	}
	vpcID := aws.ToString(vpc.Vpc.VpcId)
	t.Cleanup(func() {
		clean, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteVpc(clean, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)})
	})
	subnetA := createSubnet(t, ctx, client, vpcID, "10.34.1.0/24", region+"a")
	subnetB := createSubnet(t, ctx, client, vpcID, "10.34.2.0/24", region+"b")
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
