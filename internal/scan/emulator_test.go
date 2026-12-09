//go:build emulator

package scan_test

import (
	"context"
	"fmt"
	"os"
	"slices"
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
	"github.com/itstoni0/swale/internal/scan"
)

// TestEmulatorScansInventory creates one VPC, one bucket, and one role with the raw client.
// The first scan reads them through the awsread session.
// The second scan makes zero new versions.
// The test then deletes the VPC, and the third scan records one removal for it.
func TestEmulatorScansInventory(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	cfg := loadConfig(t)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	octet := 20 + int(time.Now().UnixNano()%200)
	cidr := fmt.Sprintf("10.%d.0.0/16", octet)
	bucketName := "swale-scan-" + suffix
	roleName := "swale-scan-" + suffix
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
	caller, err := session.Caller(ctx)
	if err != nil {
		t.Fatalf("Caller: unexpected error: %v", err)
	}
	store, err := inventory.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open store: unexpected error: %v", err)
	}
	req := scan.Request{
		Session: session,
		Store:   store,
		Sources: scan.DefaultSources(),
		Mark:    func(_ context.Context, inv inventory.Inventory) (inventory.Inventory, error) { return inv, nil },
		Scope:   scan.Scope{Account: caller.AccountID, Region: caller.Region},
	}

	first, err := scan.Run(ctx, req)
	if err != nil {
		t.Fatalf("first scan: unexpected error: %v", err)
	}
	if first.Source != inventory.SourceStartupDiscovery || len(first.Added) < 3 {
		t.Fatalf("first scan = %+v", first)
	}
	for _, typ := range []string{network.TypeVPC, s3.TypeBucket, discoveriam.TypeRole} {
		if first.Counts[typ] < 1 {
			t.Fatalf("%s count %d", typ, first.Counts[typ])
		}
	}

	vpc := inventory.Resource{Type: network.TypeVPC, ID: vpcID}
	created := []inventory.Resource{vpc, {Type: s3.TypeBucket, ID: bucketName}, {Type: discoveriam.TypeRole, ID: roleName}}
	for _, res := range created {
		rec := mustGet(t, ctx, store, res)
		if rec.Version.Number != 1 || rec.Version.Author != scan.Author || rec.Version.Reason != scan.ReasonStartup {
			t.Fatalf("%s version %+v", res.ID, rec.Version)
		}
		if rec.Resource.Account != "000000000000" {
			t.Fatalf("%s account %q", res.ID, rec.Resource.Account)
		}
		// An IAM role is global, so the store keeps no Region for it.
		wantRegion := caller.Region
		if res.Type == discoveriam.TypeRole {
			wantRegion = ""
		}
		if rec.Resource.Region != wantRegion {
			t.Fatalf("%s region %q, want %q", res.ID, rec.Resource.Region, wantRegion)
		}
	}

	second, err := scan.Run(ctx, req)
	if err != nil {
		t.Fatalf("second scan: unexpected error: %v", err)
	}
	if second.Source != inventory.SourcePoll || len(second.Added)+len(second.Changed)+len(second.Removed) != 0 {
		t.Fatalf("second scan = %+v", second)
	}

	if _, err := rawEC2.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)}); err != nil {
		t.Fatalf("delete vpc: %v", err)
	}
	third, err := scan.Run(ctx, req)
	if err != nil {
		t.Fatalf("third scan: unexpected error: %v", err)
	}
	vpcKey := mustID(t, vpc)
	if !slices.Contains(third.Removed, vpcKey) {
		t.Fatalf("third scan removed %v, want %s", third.Removed, vpcKey)
	}
	rec := mustGet(t, ctx, store, vpc)
	if !rec.Removed || rec.Version.Number != 2 || rec.Version.Reason != scan.ReasonRemoved {
		t.Fatalf("vpc record %+v", rec)
	}
	for _, res := range created[1:] {
		if got := mustGet(t, ctx, store, res); got.Removed || got.Version.Number != 1 {
			t.Fatalf("%s record %+v", res.ID, got)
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

func mustGet(t *testing.T, ctx context.Context, store inventory.Store, res inventory.Resource) inventory.Record {
	t.Helper()
	rec, err := store.Get(ctx, mustID(t, res))
	if err != nil {
		t.Fatalf("Get %s: unexpected error: %v", res.ID, err)
	}
	if rec.Resource.ID != res.ID || rec.Resource.Type != res.Type {
		t.Fatalf("record %#v", rec.Resource)
	}
	return rec
}

func mustID(t *testing.T, res inventory.Resource) string {
	t.Helper()
	id, err := inventory.ResourceID(res)
	if err != nil {
		t.Fatalf("ResourceID: unexpected error: %v", err)
	}
	return id
}
