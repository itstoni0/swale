//go:build emulator

package s3

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	s3controltypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	emulatorAccount = "000000000000"
	bucketA         = "swale-bucket-a"
	bucketB         = "swale-bucket-b"
	emulatorObject  = "object-bytes-not-for-inventory"
	emulatorKey     = "private/not-in-inventory.txt"
)

func TestEmulatorDiscoversBuckets(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	raw := awss3.NewFromConfig(loadConfig(t), func(o *awss3.Options) {
		o.UsePathStyle = true
	})
	policy := `{"Version":"2012-10-17","Statement":[{"Sid":"DenyDelete","Effect":"Deny","Principal":"*","Action":"s3:DeleteBucket","Resource":"arn:aws:s3:::swale-bucket-a"}]}`
	createBucket(t, ctx, raw, bucketA)
	createBucket(t, ctx, raw, bucketB)
	putObject(t, ctx, raw, bucketB)
	kmsKey := "arn:aws:kms:us-east-1:000000000000:key/00000000-0000-0000-0000-000000000001"
	_, err := raw.PutBucketEncryption(ctx, &awss3.PutBucketEncryptionInput{
		Bucket: aws.String(bucketA),
		ServerSideEncryptionConfiguration: &s3types.ServerSideEncryptionConfiguration{
			Rules: []s3types.ServerSideEncryptionRule{{
				ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{
					SSEAlgorithm:   s3types.ServerSideEncryptionAwsKms,
					KMSMasterKeyID: aws.String(kmsKey),
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("put encryption: %v", err)
	}
	_, err = raw.PutBucketVersioning(ctx, &awss3.PutBucketVersioningInput{
		Bucket:                  aws.String(bucketA),
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusEnabled},
	})
	if err != nil {
		t.Fatalf("put versioning a: %v", err)
	}
	_, err = raw.PutBucketVersioning(ctx, &awss3.PutBucketVersioningInput{
		Bucket:                  aws.String(bucketB),
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusSuspended},
	})
	if err != nil {
		t.Fatalf("put versioning b: %v", err)
	}
	_, err = raw.PutPublicAccessBlock(ctx, &awss3.PutPublicAccessBlockInput{
		Bucket: aws.String(bucketA),
		PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(true),
			BlockPublicPolicy:     aws.Bool(true),
			RestrictPublicBuckets: aws.Bool(true),
		},
	})
	if err != nil {
		t.Fatalf("put public access a: %v", err)
	}
	_, err = raw.PutPublicAccessBlock(ctx, &awss3.PutPublicAccessBlockInput{
		Bucket: aws.String(bucketB),
		PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(false),
			IgnorePublicAcls:      aws.Bool(false),
			BlockPublicPolicy:     aws.Bool(false),
			RestrictPublicBuckets: aws.Bool(false),
		},
	})
	if err != nil {
		t.Fatalf("put public access b: %v", err)
	}
	_, err = raw.PutBucketPolicy(ctx, &awss3.PutBucketPolicyInput{
		Bucket: aws.String(bucketA),
		Policy: aws.String(policy),
	})
	if err != nil {
		t.Fatalf("put policy: %v", err)
	}

	control := s3control.NewFromConfig(loadConfig(t), func(o *s3control.Options) {
		o.EndpointResolverV2 = customEndpoint{next: o.EndpointResolverV2}
	})
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = control.DeletePublicAccessBlock(cleanCtx, &s3control.DeletePublicAccessBlockInput{AccountId: aws.String(emulatorAccount)})
	})
	_, err = control.PutPublicAccessBlock(ctx, &s3control.PutPublicAccessBlockInput{
		AccountId: aws.String(emulatorAccount),
		PublicAccessBlockConfiguration: &s3controltypes.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(false),
			BlockPublicPolicy:     aws.Bool(false),
			RestrictPublicBuckets: aws.Bool(true),
		},
	})
	if err != nil {
		t.Fatalf("put account public access: %v", err)
	}

	sess, err := awsread.Open(ctx, awsread.Settings{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := Discover(ctx, sess)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	found := map[string]inventory.Resource{}
	var accountBlocks []inventory.Resource
	for _, res := range got.Resources {
		if res.Type == TypeAccountPublicAccessBlock {
			accountBlocks = append(accountBlocks, res)
			continue
		}
		found[res.ID] = res
	}
	if len(accountBlocks) != 1 {
		t.Fatalf("account public access blocks %#v", accountBlocks)
	}
	block := accountBlocks[0]
	if block.ID != emulatorAccount || block.Account != emulatorAccount || block.Region != os.Getenv("AWS_REGION") || block.Managed != inventory.StatusUnknown {
		t.Fatalf("account block identity %#v", block)
	}
	if attr(block, "public_access_block") != "true" || attr(block, "block_public_acls") != "true" || attr(block, "ignore_public_acls") != "false" || attr(block, "block_public_policy") != "false" || attr(block, "restrict_public_buckets") != "true" {
		t.Fatalf("account block %#v", block.Attributes)
	}
	a, ok := found[bucketA]
	if !ok {
		t.Fatalf("discovery did not find %s in %v", bucketA, ids(got.Resources))
	}
	b, ok := found[bucketB]
	if !ok {
		t.Fatalf("discovery did not find %s in %v", bucketB, ids(got.Resources))
	}
	assertBucketIdentity(t, a)
	assertBucketIdentity(t, b)
	if attr(a, "versioning") != string(s3types.BucketVersioningStatusEnabled) {
		t.Fatalf("bucket A versioning %q", attr(a, "versioning"))
	}
	if attr(b, "versioning") != string(s3types.BucketVersioningStatusSuspended) {
		t.Fatalf("bucket B versioning %q", attr(b, "versioning"))
	}
	if attr(a, "public_access_block") != "true" || attr(a, "block_public_acls") != "true" || attr(a, "ignore_public_acls") != "true" || attr(a, "block_public_policy") != "true" || attr(a, "restrict_public_buckets") != "true" {
		t.Fatalf("bucket A public access %#v", a.Attributes)
	}
	if attr(b, "public_access_block") != "true" || attr(b, "block_public_acls") != "false" || attr(b, "ignore_public_acls") != "false" || attr(b, "block_public_policy") != "false" || attr(b, "restrict_public_buckets") != "false" {
		t.Fatalf("bucket B public access %#v", b.Attributes)
	}
	if !jsonEqual(attr(a, "bucket_policy"), policy) {
		t.Fatalf("bucket A policy %s", attr(a, "bucket_policy"))
	}
	if attr(b, "bucket_policy") != "" {
		t.Fatalf("bucket B policy %s", attr(b, "bucket_policy"))
	}
	if attr(a, "encryption_rule_count") != "1" || attr(a, "encryption_1_algorithm") != string(s3types.ServerSideEncryptionAwsKms) || attr(a, "encryption_1_kms_key_id") != kmsKey {
		t.Fatalf("bucket A encryption %#v", a.Attributes)
	}
	if attr(b, "encryption_rule_count") != "1" || attr(b, "encryption_1_algorithm") != string(s3types.ServerSideEncryptionAes256) || attr(b, "encryption_1_kms_key_id") != "" {
		t.Fatalf("bucket B encryption %#v", b.Attributes)
	}
	text := dump(got)
	if strings.Contains(text, emulatorObject) || strings.Contains(text, emulatorKey) {
		t.Fatalf("discovery returned object data: %s", text)
	}
}

func assertBucketIdentity(t *testing.T, bucket inventory.Resource) {
	t.Helper()
	if bucket.Type != TypeBucket || bucket.Managed != inventory.StatusUnknown {
		t.Fatalf("type %q managed %q", bucket.Type, bucket.Managed)
	}
	if bucket.ARN != "arn:aws:s3:::"+bucket.ID {
		t.Fatalf("ARN %q", bucket.ARN)
	}
	if bucket.Account != emulatorAccount {
		t.Fatalf("account %q", bucket.Account)
	}
	if bucket.Region != os.Getenv("AWS_REGION") {
		t.Fatalf("region %q", bucket.Region)
	}
}

func createBucket(t *testing.T, ctx context.Context, client *awss3.Client, name string) {
	t.Helper()
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = client.DeleteObject(cleanCtx, &awss3.DeleteObjectInput{Bucket: aws.String(name), Key: aws.String(emulatorKey)})
		_, _ = client.DeleteBucket(cleanCtx, &awss3.DeleteBucketInput{Bucket: aws.String(name)})
	})
	_, _ = client.DeleteObject(ctx, &awss3.DeleteObjectInput{Bucket: aws.String(name), Key: aws.String(emulatorKey)})
	_, _ = client.DeleteBucket(ctx, &awss3.DeleteBucketInput{Bucket: aws.String(name)})
	if _, err := client.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String(name)}); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
}

func putObject(t *testing.T, ctx context.Context, client *awss3.Client, name string) {
	t.Helper()
	_, err := client.PutObject(ctx, &awss3.PutObjectInput{
		Bucket: aws.String(name),
		Key:    aws.String(emulatorKey),
		Body:   strings.NewReader(emulatorObject),
	})
	if err != nil {
		t.Fatalf("put object: %v", err)
	}
}

func ids(buckets []inventory.Resource) []string {
	out := make([]string, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, bucket.ID)
	}
	return out
}

func jsonEqual(got, want string) bool {
	var left, right any
	if json.Unmarshal([]byte(got), &left) != nil {
		return false
	}
	if json.Unmarshal([]byte(want), &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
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
