//go:build emulator

package startup_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/itstoni0/swale/internal/awsread"
	discoveriam "github.com/itstoni0/swale/internal/discover/iam"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/startup"
)

// TestEmulatorLoadsInventory creates one VPC, one bucket, and one role.
// The setup writes those resources with the raw client.
// Load then reads through the awsread session.
// The second Load makes zero new versions.
func TestEmulatorLoadsInventory(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cfg := loadConfig(t)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	octet := 20 + int(time.Now().UnixNano()%200)
	cidr := fmt.Sprintf("10.%d.0.0/16", octet)
	bucketName := "swale-startup-" + suffix
	roleName := "swale-startup-" + suffix
	trust := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`

	rawEC2 := ec2.NewFromConfig(cfg)
	rawS3 := awss3.NewFromConfig(cfg, func(o *awss3.Options) {
		o.UsePathStyle = true
	})
	rawIAM := iam.NewFromConfig(cfg)

	vpcID := createVPC(t, ctx, rawEC2, cidr)
	createBucket(t, ctx, rawS3, bucketName)
	createRole(t, ctx, rawIAM, roleName, trust)

	session, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	store, err := inventory.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open store: unexpected error: %v", err)
	}

	first, err := startup.Load(ctx, session, store, startup.DefaultDiscoverers())
	if err != nil {
		t.Fatalf("Load: unexpected error: %v", err)
	}
	if first.NewVersions < 3 {
		t.Fatalf("new versions %d, want at least 3", first.NewVersions)
	}
	if first.CountByType[network.TypeVPC] < 1 {
		t.Fatalf("VPC count %d", first.CountByType[network.TypeVPC])
	}
	if first.CountByType[s3.TypeBucket] < 1 {
		t.Fatalf("bucket count %d", first.CountByType[s3.TypeBucket])
	}
	if first.CountByType[discoveriam.TypeRole] < 1 {
		t.Fatalf("role count %d", first.CountByType[discoveriam.TypeRole])
	}

	created := []inventory.Resource{
		{Type: network.TypeVPC, ID: vpcID},
		{Type: s3.TypeBucket, ID: bucketName},
		{Type: discoveriam.TypeRole, ID: roleName},
	}
	for _, res := range created {
		rec := mustGet(t, ctx, store, res)
		if rec.Version.Number != 1 {
			t.Fatalf("%s version %d, want 1", res.ID, rec.Version.Number)
		}
		if rec.Version.Author != startup.Author || rec.Version.Reason != startup.Reason {
			t.Fatalf("%s author %q reason %q", res.ID, rec.Version.Author, rec.Version.Reason)
		}
		if rec.Version.Source != inventory.SourceStartupDiscovery {
			t.Fatalf("%s source %q", res.ID, rec.Version.Source)
		}
		if rec.Resource.Account != "000000000000" {
			t.Fatalf("%s account %q", res.ID, rec.Resource.Account)
		}
	}

	second, err := startup.Load(ctx, session, store, startup.DefaultDiscoverers())
	if err != nil {
		t.Fatalf("second Load: unexpected error: %v", err)
	}
	if second.NewVersions != 0 {
		t.Fatalf("second new versions %d, want 0", second.NewVersions)
	}
	if second.Unchanged < 3 {
		t.Fatalf("second unchanged %d, want at least 3", second.Unchanged)
	}
	for _, res := range created {
		history, err := store.History(ctx, mustID(t, res))
		if err != nil {
			t.Fatalf("History %s: unexpected error: %v", res.ID, err)
		}
		if len(history) != 1 {
			t.Fatalf("%s history length %d, want 1", res.ID, len(history))
		}
	}
}

func requireEmulatorEnv(t *testing.T) {
	t.Helper()
	if os.Getenv("AWS_ENDPOINT_URL") == "" {
		t.Fatal("AWS_ENDPOINT_URL is empty")
	}
	if os.Getenv("AWS_REGION") == "" {
		t.Fatal("AWS_REGION is empty")
	}
	if os.Getenv("AWS_CA_BUNDLE") == "" {
		t.Fatal("AWS_CA_BUNDLE is empty")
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

func createVPC(t *testing.T, ctx context.Context, client *ec2.Client, cidr string) string {
	t.Helper()
	out, err := client.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: aws.String(cidr)})
	if err != nil {
		t.Fatalf("create vpc: %v", err)
	}
	if out.Vpc == nil || out.Vpc.VpcId == nil || *out.Vpc.VpcId == "" {
		t.Fatal("create vpc returned no id")
	}
	id := *out.Vpc.VpcId
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteVpc(cleanCtx, &ec2.DeleteVpcInput{VpcId: aws.String(id)})
	})
	return id
}

func createBucket(t *testing.T, ctx context.Context, client *awss3.Client, name string) {
	t.Helper()
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteBucket(cleanCtx, &awss3.DeleteBucketInput{Bucket: aws.String(name)})
	})
	if _, err := client.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String(name)}); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
}

func createRole(t *testing.T, ctx context.Context, client *iam.Client, name, trust string) {
	t.Helper()
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteRole(cleanCtx, &iam.DeleteRoleInput{RoleName: aws.String(name)})
	})
	if _, err := client.CreateRole(ctx, &iam.CreateRoleInput{
		RoleName:                 aws.String(name),
		AssumeRolePolicyDocument: aws.String(trust),
	}); err != nil {
		t.Fatalf("create role: %v", err)
	}
}
