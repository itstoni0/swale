// Package s3 discovers S3 buckets in one AWS Region.
// The package calls S3 through an awsread session.
// Discover reads encryption, the version status, the public access block, and the bucket policy.
// Discover returns inventory values.
// Discover does not store the resources.
// Discover does not read object bytes.
// Discover does not call GetObject or HeadObject.
package s3

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why Discover refused the call.
var (
	ErrNilSession  = errors.New("session is nil")
	ErrNilContext  = errors.New("context is nil")
	errEmptyRegion = errors.New("region is empty")
)

// TypeBucket is the inventory type for an S3 bucket.
const TypeBucket = "aws_s3_bucket"

// These API error codes mean the bucket has no such setting.
const (
	codeNoEncryption   = "ServerSideEncryptionConfigurationNotFoundError"
	codeNoPublicAccess = "NoSuchPublicAccessBlockConfiguration"
	codeNoPolicy       = "NoSuchBucketPolicy"
)

// api is the set of read calls for one bucket discovery.
type api interface {
	ListBuckets(context.Context, *awss3.ListBucketsInput, ...func(*awss3.Options)) (*awss3.ListBucketsOutput, error)
	HeadBucket(context.Context, *awss3.HeadBucketInput, ...func(*awss3.Options)) (*awss3.HeadBucketOutput, error)
	GetBucketEncryption(context.Context, *awss3.GetBucketEncryptionInput, ...func(*awss3.Options)) (*awss3.GetBucketEncryptionOutput, error)
	GetBucketVersioning(context.Context, *awss3.GetBucketVersioningInput, ...func(*awss3.Options)) (*awss3.GetBucketVersioningOutput, error)
	GetPublicAccessBlock(context.Context, *awss3.GetPublicAccessBlockInput, ...func(*awss3.Options)) (*awss3.GetPublicAccessBlockOutput, error)
	GetBucketPolicy(context.Context, *awss3.GetBucketPolicyInput, ...func(*awss3.Options)) (*awss3.GetBucketPolicyOutput, error)
}

// Compile-time check: the SDK client implements api.
var _ api = (*awss3.Client)(nil)

// bucket is the settings for one S3 bucket before conversion.
// The public result is an inventory resource.
type bucket struct {
	id           string
	arn          string
	account      string
	region       string
	encryption   []encryptionRule
	versioning   string
	publicAccess publicAccessBlock
	policy       string
}

// encryptionRule is one server-side encryption rule.
// Algorithm is the SSE algorithm, for example AES256 or aws:kms.
// KMSKeyID is the KMS key identifier.
// KMSKeyID is empty when the rule does not use a KMS key.
type encryptionRule struct {
	Algorithm string
	KMSKeyID  string
}

// publicAccessBlock is the bucket public access block.
// Set is false when the bucket has no public access block.
type publicAccessBlock struct {
	Set                   bool
	BlockPublicAcls       bool
	IgnorePublicAcls      bool
	BlockPublicPolicy     bool
	RestrictPublicBuckets bool
}

// Discover returns the S3 buckets in the session Region.
// Each bucket is an inventory resource.
// The managed status is unknown.
// Discover returns no object bytes.
func Discover(ctx context.Context, sess *awsread.Session) (inventory.Inventory, error) {
	if err := validate(ctx, sess); err != nil {
		return inventory.Inventory{}, err
	}
	caller, err := sess.Caller(ctx)
	if err != nil {
		return inventory.Inventory{}, fmt.Errorf("discover buckets: %w", err)
	}
	return collect(ctx, newAPI(sess), caller.AccountID, caller.Region)
}

// newAPI builds the S3 client from the read-only session.
// A custom endpoint uses path-style addresses.
// Path-style addresses keep the emulator TLS name valid.
func newAPI(sess *awsread.Session) api {
	return awss3.NewFromConfig(sess.Config(), func(o *awss3.Options) {
		if os.Getenv("AWS_ENDPOINT_URL") != "" {
			o.UsePathStyle = true
		}
	})
}

func validate(ctx context.Context, sess *awsread.Session) error {
	if sess == nil {
		return fmt.Errorf("discover buckets: %w", ErrNilSession)
	}
	if ctx == nil {
		return fmt.Errorf("discover buckets: %w", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("discover buckets: %w", err)
	}
	return nil
}

func collect(ctx context.Context, client api, account, region string) (inventory.Inventory, error) {
	region = strings.TrimSpace(region)
	if region == "" {
		return inventory.Inventory{}, fmt.Errorf("discover buckets: %w", errEmptyRegion)
	}
	var found []bucket
	seen := map[string]struct{}{}
	var token *string
	for {
		out, err := client.ListBuckets(ctx, &awss3.ListBucketsInput{ContinuationToken: token})
		if err != nil {
			return inventory.Inventory{}, fmt.Errorf("discover buckets: list buckets: %w", err)
		}
		if out == nil {
			return inventory.Inventory{}, errors.New("discover buckets: list buckets returned no output")
		}
		for _, item := range out.Buckets {
			one, keep, err := oneBucket(ctx, client, account, region, item)
			if err != nil {
				return inventory.Inventory{}, err
			}
			if keep {
				found = append(found, one)
			}
		}
		next, more, err := advanceToken(seen, out.ContinuationToken)
		if err != nil {
			return inventory.Inventory{}, fmt.Errorf("discover buckets: %w", err)
		}
		if !more {
			break
		}
		token = aws.String(next)
	}
	slices.SortFunc(found, func(a, b bucket) int {
		return strings.Compare(a.id, b.id)
	})
	resources := make([]inventory.Resource, 0, len(found))
	for _, item := range found {
		resources = append(resources, item.asResource())
	}
	return inventory.Inventory{Resources: resources}, nil
}

func oneBucket(ctx context.Context, client api, account, region string, item s3types.Bucket) (bucket, bool, error) {
	name := strings.TrimSpace(aws.ToString(item.Name))
	if name == "" {
		return bucket{}, false, errors.New("discover buckets: bucket name is empty")
	}
	listed := strings.TrimSpace(aws.ToString(item.BucketRegion))
	if listed != "" && listed != region {
		return bucket{}, false, nil
	}
	head, err := client.HeadBucket(ctx, &awss3.HeadBucketInput{Bucket: aws.String(name)})
	if err != nil {
		hint := regionFromError(err)
		if hint != "" && hint != region {
			return bucket{}, false, nil
		}
		return bucket{}, false, fmt.Errorf("discover buckets: read bucket region %q: %w", name, err)
	}
	if head == nil {
		return bucket{}, false, fmt.Errorf("discover buckets: read bucket region %q returned no output", name)
	}
	got := strings.TrimSpace(aws.ToString(head.BucketRegion))
	if got == "" {
		got = listed
	}
	if got == "" {
		return bucket{}, false, fmt.Errorf("discover buckets: bucket %q region is empty", name)
	}
	if got != region {
		return bucket{}, false, nil
	}
	one, err := readSettings(ctx, client, name)
	if err != nil {
		return bucket{}, false, err
	}
	one.id = name
	one.arn = "arn:aws:s3:::" + name
	one.account = account
	one.region = region
	return one, true, nil
}

func readSettings(ctx context.Context, client api, name string) (bucket, error) {
	rules, err := readEncryption(ctx, client, name)
	if err != nil {
		return bucket{}, err
	}
	versioning, err := readVersioning(ctx, client, name)
	if err != nil {
		return bucket{}, err
	}
	access, err := readPublicAccess(ctx, client, name)
	if err != nil {
		return bucket{}, err
	}
	policy, err := readPolicy(ctx, client, name)
	if err != nil {
		return bucket{}, err
	}
	return bucket{
		encryption:   rules,
		versioning:   versioning,
		publicAccess: access,
		policy:       policy,
	}, nil
}

func (b bucket) asResource() inventory.Resource {
	var attrs map[string]string
	if len(b.encryption) > 0 {
		attrs = addString(attrs, "encryption_rule_count", strconv.Itoa(len(b.encryption)))
	}
	for i, rule := range b.encryption {
		n := strconv.Itoa(i + 1)
		attrs = addString(attrs, "encryption_"+n+"_algorithm", rule.Algorithm)
		attrs = addString(attrs, "encryption_"+n+"_kms_key_id", rule.KMSKeyID)
	}
	attrs = addString(attrs, "versioning", b.versioning)
	if b.publicAccess.Set {
		attrs = addString(attrs, "public_access_block", "true")
		attrs = addString(attrs, "block_public_acls", boolText(b.publicAccess.BlockPublicAcls))
		attrs = addString(attrs, "ignore_public_acls", boolText(b.publicAccess.IgnorePublicAcls))
		attrs = addString(attrs, "block_public_policy", boolText(b.publicAccess.BlockPublicPolicy))
		attrs = addString(attrs, "restrict_public_buckets", boolText(b.publicAccess.RestrictPublicBuckets))
	}
	attrs = addString(attrs, "bucket_policy", b.policy)
	return inventory.Resource{
		Type:       TypeBucket,
		ID:         b.id,
		ARN:        b.arn,
		Account:    b.account,
		Region:     b.region,
		Managed:    inventory.StatusUnknown,
		Attributes: attrs,
	}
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

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func readEncryption(ctx context.Context, client api, name string) ([]encryptionRule, error) {
	out, err := client.GetBucketEncryption(ctx, &awss3.GetBucketEncryptionInput{Bucket: aws.String(name)})
	if absent(err, codeNoEncryption) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("discover buckets: read encryption %q: %w", name, err)
	}
	if out == nil {
		return nil, fmt.Errorf("discover buckets: read encryption %q returned no output", name)
	}
	if out.ServerSideEncryptionConfiguration == nil {
		return nil, nil
	}
	var rules []encryptionRule
	for _, rule := range out.ServerSideEncryptionConfiguration.Rules {
		if rule.ApplyServerSideEncryptionByDefault == nil {
			continue
		}
		algorithm := strings.TrimSpace(string(rule.ApplyServerSideEncryptionByDefault.SSEAlgorithm))
		if algorithm == "" {
			continue
		}
		rules = append(rules, encryptionRule{
			Algorithm: algorithm,
			KMSKeyID:  strings.TrimSpace(aws.ToString(rule.ApplyServerSideEncryptionByDefault.KMSMasterKeyID)),
		})
	}
	return rules, nil
}

func readVersioning(ctx context.Context, client api, name string) (string, error) {
	out, err := client.GetBucketVersioning(ctx, &awss3.GetBucketVersioningInput{Bucket: aws.String(name)})
	if err != nil {
		return "", fmt.Errorf("discover buckets: read versioning %q: %w", name, err)
	}
	if out == nil {
		return "", fmt.Errorf("discover buckets: read versioning %q returned no output", name)
	}
	return strings.TrimSpace(string(out.Status)), nil
}

func readPublicAccess(ctx context.Context, client api, name string) (publicAccessBlock, error) {
	out, err := client.GetPublicAccessBlock(ctx, &awss3.GetPublicAccessBlockInput{Bucket: aws.String(name)})
	if absent(err, codeNoPublicAccess) {
		return publicAccessBlock{}, nil
	}
	if err != nil {
		return publicAccessBlock{}, fmt.Errorf("discover buckets: read public access block %q: %w", name, err)
	}
	if out == nil {
		return publicAccessBlock{}, fmt.Errorf("discover buckets: read public access block %q returned no output", name)
	}
	cfg := out.PublicAccessBlockConfiguration
	if cfg == nil {
		return publicAccessBlock{}, nil
	}
	return publicAccessBlock{
		Set:                   true,
		BlockPublicAcls:       aws.ToBool(cfg.BlockPublicAcls),
		IgnorePublicAcls:      aws.ToBool(cfg.IgnorePublicAcls),
		BlockPublicPolicy:     aws.ToBool(cfg.BlockPublicPolicy),
		RestrictPublicBuckets: aws.ToBool(cfg.RestrictPublicBuckets),
	}, nil
}

func readPolicy(ctx context.Context, client api, name string) (string, error) {
	out, err := client.GetBucketPolicy(ctx, &awss3.GetBucketPolicyInput{Bucket: aws.String(name)})
	if absent(err, codeNoPolicy) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("discover buckets: read bucket policy %q: %w", name, err)
	}
	if out == nil {
		return "", fmt.Errorf("discover buckets: read bucket policy %q returned no output", name)
	}
	return strings.TrimSpace(aws.ToString(out.Policy)), nil
}

func absent(err error, code string) bool {
	if err == nil {
		return false
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode() == code
	}
	return false
}

func advanceToken(seen map[string]struct{}, token *string) (string, bool, error) {
	next := strings.TrimSpace(aws.ToString(token))
	if next == "" {
		return "", false, nil
	}
	if _, ok := seen[next]; ok {
		return "", false, errors.New("page token repeats")
	}
	seen[next] = struct{}{}
	return next, true, nil
}

func regionFromError(err error) string {
	var resp *smithyhttp.ResponseError
	if !errors.As(err, &resp) {
		return ""
	}
	httpResp := resp.HTTPResponse()
	if httpResp == nil || httpResp.Response == nil {
		return ""
	}
	return strings.TrimSpace(httpResp.Header.Get("x-amz-bucket-region"))
}
