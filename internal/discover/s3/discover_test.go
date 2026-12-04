package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	testAccount = "111122223333"
	testRegion  = "us-east-1"
	objectBody  = "object-bytes-not-for-inventory"
	objectKey   = "private/not-in-inventory.txt"
)

func TestNewAPIUsesTheReadOnlySession(t *testing.T) {
	setAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", "")
	deny := &denyClient{}
	sess := openSession(t, awsread.Settings{HTTPClient: deny})
	client := newAPI(sess).(*awss3.Client)
	if client.Options().UsePathStyle {
		t.Fatal("UsePathStyle is true for an empty endpoint")
	}
	before := deny.calls
	_, err := client.CreateBucket(context.Background(), &awss3.CreateBucketInput{Bucket: aws.String("swale-bucket-a")})
	if !errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("CreateBucket error %v does not wrap %v", err, awsread.ErrNotReadOnly)
	}
	if deny.calls != before {
		t.Fatalf("CreateBucket made %d network call(s)", deny.calls-before)
	}
	_, err = client.HeadBucket(context.Background(), &awss3.HeadBucketInput{Bucket: aws.String("swale-bucket-a")})
	if errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatal("HeadBucket was refused")
	}
	if deny.calls == before {
		t.Fatal("HeadBucket made no network call")
	}
}

func TestNewAPIUsesPathStyleForACustomEndpoint(t *testing.T) {
	setAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", "https://127.0.0.1:9297")
	sess := openSession(t, awsread.Settings{HTTPClient: &denyClient{}})
	client := newAPI(sess).(*awss3.Client)
	if !client.Options().UsePathStyle {
		t.Fatal("UsePathStyle is false for a custom endpoint")
	}
}

func TestDiscoverRejectsBadInput(t *testing.T) {
	ctx := context.Background()
	_, err := Discover(nil, nil)
	if !errors.Is(err, ErrNilSession) {
		t.Fatalf("nil session error %v", err)
	}
	_, err = Discover(nil, &awsread.Session{})
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context error %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = Discover(canceled, &awsread.Session{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error %v", err)
	}
}

func TestDiscoverReturnsCallerError(t *testing.T) {
	setAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", "")
	sess := openSession(t, awsread.Settings{HTTPClient: &denyClient{}})
	_, err := Discover(context.Background(), sess)
	if err == nil {
		t.Fatal("Discover returned no error")
	}
	if errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("caller error %v", err)
	}
	if !strings.Contains(err.Error(), "discover buckets:") {
		t.Fatalf("error %q does not name discover buckets", err)
	}
}

func TestDiscoverReturnsListErrorFromTheSession(t *testing.T) {
	setAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", "https://127.0.0.1:9297")
	script := &scriptClient{fn: func(req *http.Request) (*http.Response, error) {
		if requestAction(req) == "GetCallerIdentity" {
			body := "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>" + testAccount + "</Account><Arn>arn:aws:iam::" + testAccount + ":user/discovery</Arn><UserId>AIDATEST</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"
			return xmlResponse(http.StatusOK, body), nil
		}
		return xmlResponse(http.StatusBadRequest, "<Error><Code>TestFault</Code></Error>"), nil
	}}
	sess := openSession(t, awsread.Settings{HTTPClient: script})
	_, err := Discover(context.Background(), sess)
	if err == nil {
		t.Fatal("Discover returned no error")
	}
	if !strings.Contains(err.Error(), "list buckets") {
		t.Fatalf("error %q does not name list buckets", err)
	}
	if script.calls == 0 {
		t.Fatal("Discover made no HTTP call")
	}
}

func TestDiscoverBuckets(t *testing.T) {
	key := "arn:aws:kms:us-east-1:111122223333:key/00000000-0000-0000-0000-000000000001"
	policy := `{"Version":"2012-10-17","Statement":[{"Effect":"Deny","Action":"s3:DeleteBucket"}]}`
	fake := &fakeS3{
		pages: []listPage{
			{
				buckets: []s3types.Bucket{
					{Name: aws.String("  swale-bucket-b  "), BucketRegion: aws.String(testRegion)},
					{Name: aws.String("other-region"), BucketRegion: aws.String("eu-west-1")},
					{Name: aws.String("redirected"), BucketRegion: aws.String("")},
				},
				token: aws.String("page-2"),
			},
			{
				buckets: []s3types.Bucket{
					{Name: aws.String("swale-bucket-a")},
					{Name: aws.String("head-region"), BucketRegion: aws.String(testRegion)},
				},
			},
		},
		heads: map[string]headResult{
			"swale-bucket-b": {region: testRegion},
			"redirected":     {err: regionError("eu-west-1")},
			"swale-bucket-a": {region: testRegion},
			"head-region":    {region: ""},
		},
		enc: map[string]encResult{
			"swale-bucket-b": {out: &awss3.GetBucketEncryptionOutput{
				ServerSideEncryptionConfiguration: &s3types.ServerSideEncryptionConfiguration{
					Rules: []s3types.ServerSideEncryptionRule{
						{},
						{ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{}},
						{ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{
							SSEAlgorithm: s3types.ServerSideEncryptionAes256,
						}},
					},
				},
			}},
			"swale-bucket-a": {out: &awss3.GetBucketEncryptionOutput{
				ServerSideEncryptionConfiguration: &s3types.ServerSideEncryptionConfiguration{
					Rules: []s3types.ServerSideEncryptionRule{
						{ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{
							SSEAlgorithm:   s3types.ServerSideEncryptionAwsKms,
							KMSMasterKeyID: aws.String("  " + key + "  "),
						}},
					},
				},
			}},
			"head-region": {err: apiError(codeNoEncryption)},
		},
		ver: map[string]verResult{
			"swale-bucket-b": {out: &awss3.GetBucketVersioningOutput{Status: s3types.BucketVersioningStatusEnabled}},
			"swale-bucket-a": {out: &awss3.GetBucketVersioningOutput{}},
			"head-region":    {out: &awss3.GetBucketVersioningOutput{Status: "Custom"}},
		},
		pab: map[string]pabResult{
			"swale-bucket-b": {out: &awss3.GetPublicAccessBlockOutput{
				PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
					IgnorePublicAcls:      aws.Bool(true),
					BlockPublicPolicy:     aws.Bool(false),
					RestrictPublicBuckets: aws.Bool(true),
				},
			}},
			"swale-bucket-a": {err: apiError(codeNoPublicAccess)},
			"head-region":    {out: &awss3.GetPublicAccessBlockOutput{}},
		},
		pol: map[string]polResult{
			"swale-bucket-b": {policy: "  " + policy + "  "},
			"swale-bucket-a": {err: apiError(codeNoPolicy)},
			"head-region":    {},
		},
	}
	got, err := collect(context.Background(), fake, testAccount, "  "+testRegion+"  ")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(got.Resources) != 3 {
		t.Fatalf("bucket count %d, want 3: %#v", len(got.Resources), got.Resources)
	}
	if got.Resources[0].ID != "head-region" || got.Resources[1].ID != "swale-bucket-a" || got.Resources[2].ID != "swale-bucket-b" {
		t.Fatalf("order %q %q %q", got.Resources[0].ID, got.Resources[1].ID, got.Resources[2].ID)
	}
	b := got.Resources[2]
	if b.Type != TypeBucket || b.ARN != "arn:aws:s3:::swale-bucket-b" || b.Account != testAccount || b.Region != testRegion || b.Managed != inventory.StatusUnknown {
		t.Fatalf("identity %#v", b)
	}
	if attr(b, "versioning") != "Enabled" || attr(b, "bucket_policy") != policy {
		t.Fatalf("settings versioning %q policy %q", attr(b, "versioning"), attr(b, "bucket_policy"))
	}
	if attr(b, "public_access_block") != "true" || attr(b, "block_public_acls") != "false" || attr(b, "ignore_public_acls") != "true" || attr(b, "block_public_policy") != "false" || attr(b, "restrict_public_buckets") != "true" {
		t.Fatalf("public access %#v", b.Attributes)
	}
	if attr(b, "encryption_rule_count") != "1" || attr(b, "encryption_1_algorithm") != "AES256" || attr(b, "encryption_1_kms_key_id") != "" {
		t.Fatalf("encryption %#v", b.Attributes)
	}
	a := got.Resources[1]
	if attr(a, "versioning") != "" || attr(a, "bucket_policy") != "" || attr(a, "public_access_block") != "" {
		t.Fatalf("absent settings %#v", a.Attributes)
	}
	if attr(a, "encryption_1_algorithm") != "aws:kms" || attr(a, "encryption_1_kms_key_id") != key {
		t.Fatalf("kms encryption %#v", a.Attributes)
	}
	if attr(got.Resources[0], "versioning") != "Custom" || attr(got.Resources[0], "public_access_block") != "" || attr(got.Resources[0], "encryption_rule_count") != "" || attr(got.Resources[0], "bucket_policy") != "" {
		t.Fatalf("head region fallback %#v", got.Resources[0].Attributes)
	}
	text := strings.ToLower(dump(got))
	if strings.Contains(text, objectBody) || strings.Contains(text, objectKey) {
		t.Fatalf("result holds object data: %s", text)
	}
	for _, call := range fake.calls {
		op, _, _ := strings.Cut(call, ":")
		switch op {
		case "ListBuckets", "HeadBucket", "GetBucketEncryption", "GetBucketVersioning", "GetPublicAccessBlock", "GetBucketPolicy":
		default:
			t.Fatalf("call %s is outside the bucket settings reads", call)
		}
	}
	for _, call := range fake.calls {
		if strings.Contains(call, "other-region") || strings.Contains(call, "redirected") {
			if strings.HasPrefix(call, "Get") {
				t.Fatalf("skipped bucket had a settings read: %s", call)
			}
		}
	}
	if containsCall(fake.calls, "HeadBucket:other-region") {
		t.Fatal("HeadBucket ran for a bucket in another Region")
	}
	if !containsCall(fake.calls, "ListBuckets") {
		t.Fatal("ListBuckets did not run")
	}
}

func TestDiscoverListFailures(t *testing.T) {
	ctx := context.Background()
	_, err := collect(ctx, &fakeS3{}, testAccount, " ")
	if !errors.Is(err, errEmptyRegion) {
		t.Fatalf("empty region error %v", err)
	}
	listErr := errors.New("list failed")
	_, err = collect(ctx, &fakeS3{listErr: listErr}, testAccount, testRegion)
	if !errors.Is(err, listErr) {
		t.Fatalf("list error %v", err)
	}
	_, err = collect(ctx, &fakeS3{nilList: true}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "no output") {
		t.Fatalf("nil list error %v", err)
	}
	_, err = collect(ctx, &fakeS3{pages: []listPage{{
		buckets: []s3types.Bucket{{Name: aws.String("   ")}},
	}}}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "bucket name is empty") {
		t.Fatalf("empty name error %v", err)
	}
	repeat := &fakeS3{pages: []listPage{
		{token: aws.String("again")},
		{token: aws.String("again")},
	}}
	_, err = collect(ctx, repeat, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "page token repeats") {
		t.Fatalf("repeat token error %v", err)
	}
}

func TestDiscoverHeadFailures(t *testing.T) {
	ctx := context.Background()
	headErr := errors.New("head failed")
	_, err := collect(ctx, &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {err: headErr}},
	}, testAccount, testRegion)
	if !errors.Is(err, headErr) {
		t.Fatalf("head error %v", err)
	}
	_, err = collect(ctx, &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {err: regionError(testRegion)}},
	}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "read bucket region") {
		t.Fatalf("same region hint error %v", err)
	}
	_, err = collect(ctx, &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {err: regionError("  ")}},
	}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "read bucket region") {
		t.Fatalf("blank hint error %v", err)
	}
	_, err = collect(ctx, &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {nilOut: true}},
	}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "no output") {
		t.Fatalf("nil head error %v", err)
	}
	_, err = collect(ctx, &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {}},
	}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "region is empty") {
		t.Fatalf("empty head region error %v", err)
	}
	got, err := collect(ctx, &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {region: "eu-west-1"}},
	}, testAccount, testRegion)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Resources) != 0 {
		t.Fatalf("out of region buckets %#v", got.Resources)
	}
}

func TestDiscoverSettingFailures(t *testing.T) {
	ctx := context.Background()
	plain := errors.New("plain failure")
	apiFault := apiError("AccessDenied")
	cases := []struct {
		name string
		fake *fakeS3
		want string
	}{
		{name: "encryption error", fake: settingsFake(encResult{err: plain}), want: "read encryption"},
		{name: "encryption api error", fake: settingsFake(encResult{err: apiFault}), want: "read encryption"},
		{name: "encryption nil", fake: settingsFake(encResult{nilOut: true}), want: "read encryption"},
		{name: "versioning error", fake: withVer(verResult{err: plain}), want: "read versioning"},
		{name: "versioning nil", fake: withVer(verResult{nilOut: true}), want: "read versioning"},
		{name: "public access error", fake: withPAB(pabResult{err: plain}), want: "read public access block"},
		{name: "public access nil", fake: withPAB(pabResult{nilOut: true}), want: "read public access block"},
		{name: "policy error", fake: withPol(polResult{err: plain}), want: "read bucket policy"},
		{name: "policy nil", fake: withPol(polResult{nilOut: true}), want: "read bucket policy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := collect(ctx, tc.fake, testAccount, testRegion)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want text %q", err, tc.want)
			}
		})
	}
}

func TestDiscoverNilEncryptionConfiguration(t *testing.T) {
	got, err := collect(context.Background(), &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs"), BucketRegion: aws.String(testRegion)}}}},
		heads: map[string]headResult{"logs": {region: testRegion}},
		enc:   map[string]encResult{"logs": {out: &awss3.GetBucketEncryptionOutput{}}},
		ver:   map[string]verResult{"logs": {out: &awss3.GetBucketVersioningOutput{Status: s3types.BucketVersioningStatusSuspended}}},
		pab:   map[string]pabResult{"logs": {err: apiError(codeNoPublicAccess)}},
		pol:   map[string]polResult{"logs": {err: apiError(codeNoPolicy), wrapAbsent: true}},
	}, testAccount, testRegion)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Resources) != 1 || attr(got.Resources[0], "encryption_rule_count") != "" || attr(got.Resources[0], "versioning") != "Suspended" || attr(got.Resources[0], "bucket_policy") != "" {
		t.Fatalf("bucket %#v", got.Resources)
	}
}

func TestRegionFromError(t *testing.T) {
	if regionFromError(errors.New("plain")) != "" {
		t.Fatal("plain error returned a region")
	}
	if regionFromError(&smithyhttp.ResponseError{Err: errors.New("x")}) != "" {
		t.Fatal("nil response returned a region")
	}
	if regionFromError(&smithyhttp.ResponseError{Response: &smithyhttp.Response{}, Err: errors.New("x")}) != "" {
		t.Fatal("nil http response returned a region")
	}
	resp := &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{
			Header: http.Header{"X-Amz-Bucket-Region": []string{"  eu-west-1  "}},
		}},
		Err: errors.New("redirect"),
	}
	if got := regionFromError(resp); got != "eu-west-1" {
		t.Fatalf("region %q", got)
	}
	if absent(nil, codeNoPolicy) {
		t.Fatal("nil error is an absent setting")
	}
	if absent(errors.New("plain"), codeNoPolicy) {
		t.Fatal("plain error is an absent setting")
	}
	if !absent(apiError(codeNoPolicy), codeNoPolicy) {
		t.Fatal("matching code is not absent")
	}
	if absent(apiError("AccessDenied"), codeNoPolicy) {
		t.Fatal("other code is absent")
	}
}

func settingsFake(enc encResult) *fakeS3 {
	return &fakeS3{
		pages: []listPage{{buckets: []s3types.Bucket{{Name: aws.String("logs")}}}},
		heads: map[string]headResult{"logs": {region: testRegion}},
		enc:   map[string]encResult{"logs": enc},
	}
}

func withVer(ver verResult) *fakeS3 {
	fake := settingsFake(encResult{err: apiError(codeNoEncryption)})
	fake.ver = map[string]verResult{"logs": ver}
	return fake
}

func withPAB(pab pabResult) *fakeS3 {
	fake := withVer(verResult{out: &awss3.GetBucketVersioningOutput{}})
	fake.pab = map[string]pabResult{"logs": pab}
	return fake
}

func withPol(pol polResult) *fakeS3 {
	fake := withPAB(pabResult{err: apiError(codeNoPublicAccess)})
	fake.pol = map[string]polResult{"logs": pol}
	return fake
}

type listPage struct {
	buckets []s3types.Bucket
	token   *string
}

type headResult struct {
	region string
	err    error
	nilOut bool
}

type encResult struct {
	out    *awss3.GetBucketEncryptionOutput
	err    error
	nilOut bool
}

type verResult struct {
	out    *awss3.GetBucketVersioningOutput
	err    error
	nilOut bool
}

type pabResult struct {
	out    *awss3.GetPublicAccessBlockOutput
	err    error
	nilOut bool
}

type polResult struct {
	policy     string
	err        error
	nilOut     bool
	wrapAbsent bool
}

type fakeS3 struct {
	pages   []listPage
	n       int
	listErr error
	nilList bool
	heads   map[string]headResult
	enc     map[string]encResult
	ver     map[string]verResult
	pab     map[string]pabResult
	pol     map[string]polResult
	calls   []string
}

func (f *fakeS3) ListBuckets(context.Context, *awss3.ListBucketsInput, ...func(*awss3.Options)) (*awss3.ListBucketsOutput, error) {
	f.calls = append(f.calls, "ListBuckets")
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.nilList {
		return nil, nil
	}
	if f.n >= len(f.pages) {
		return nil, errors.New("unexpected list page")
	}
	page := f.pages[f.n]
	f.n++
	return &awss3.ListBucketsOutput{Buckets: page.buckets, ContinuationToken: page.token}, nil
}

func (f *fakeS3) HeadBucket(_ context.Context, in *awss3.HeadBucketInput, _ ...func(*awss3.Options)) (*awss3.HeadBucketOutput, error) {
	name := aws.ToString(in.Bucket)
	f.calls = append(f.calls, "HeadBucket:"+name)
	h, ok := f.heads[name]
	if !ok {
		return nil, errors.New("unexpected head " + name)
	}
	if h.err != nil {
		return nil, h.err
	}
	if h.nilOut {
		return nil, nil
	}
	return &awss3.HeadBucketOutput{BucketRegion: aws.String(h.region)}, nil
}

func (f *fakeS3) GetBucketEncryption(_ context.Context, in *awss3.GetBucketEncryptionInput, _ ...func(*awss3.Options)) (*awss3.GetBucketEncryptionOutput, error) {
	name := aws.ToString(in.Bucket)
	f.calls = append(f.calls, "GetBucketEncryption:"+name)
	item, ok := f.enc[name]
	if !ok {
		return nil, errors.New("unexpected encryption " + name)
	}
	if item.err != nil {
		return nil, item.err
	}
	if item.nilOut {
		return nil, nil
	}
	return item.out, nil
}

func (f *fakeS3) GetBucketVersioning(_ context.Context, in *awss3.GetBucketVersioningInput, _ ...func(*awss3.Options)) (*awss3.GetBucketVersioningOutput, error) {
	name := aws.ToString(in.Bucket)
	f.calls = append(f.calls, "GetBucketVersioning:"+name)
	item, ok := f.ver[name]
	if !ok {
		return nil, errors.New("unexpected versioning " + name)
	}
	if item.err != nil {
		return nil, item.err
	}
	if item.nilOut {
		return nil, nil
	}
	return item.out, nil
}

func (f *fakeS3) GetPublicAccessBlock(_ context.Context, in *awss3.GetPublicAccessBlockInput, _ ...func(*awss3.Options)) (*awss3.GetPublicAccessBlockOutput, error) {
	name := aws.ToString(in.Bucket)
	f.calls = append(f.calls, "GetPublicAccessBlock:"+name)
	item, ok := f.pab[name]
	if !ok {
		return nil, errors.New("unexpected public access " + name)
	}
	if item.err != nil {
		return nil, item.err
	}
	if item.nilOut {
		return nil, nil
	}
	return item.out, nil
}

func (f *fakeS3) GetBucketPolicy(_ context.Context, in *awss3.GetBucketPolicyInput, _ ...func(*awss3.Options)) (*awss3.GetBucketPolicyOutput, error) {
	name := aws.ToString(in.Bucket)
	f.calls = append(f.calls, "GetBucketPolicy:"+name)
	item, ok := f.pol[name]
	if !ok {
		return nil, errors.New("unexpected policy " + name)
	}
	if item.wrapAbsent {
		return nil, fmtError(item.err)
	}
	if item.err != nil {
		return nil, item.err
	}
	if item.nilOut {
		return nil, nil
	}
	return &awss3.GetBucketPolicyOutput{Policy: aws.String(item.policy)}, nil
}

type apiFault struct {
	code string
}

func (e apiFault) Error() string                 { return e.code }
func (e apiFault) ErrorCode() string             { return e.code }
func (e apiFault) ErrorMessage() string          { return e.code }
func (e apiFault) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

func apiError(code string) error {
	return &smithy.OperationError{
		ServiceID:     "S3",
		OperationName: "GetBucketEncryption",
		Err:           &apiFault{code: code},
	}
}

func regionError(region string) error {
	header := http.Header{}
	if region != "" {
		header.Set("x-amz-bucket-region", region)
	}
	return &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{Header: header, StatusCode: http.StatusMovedPermanently}},
		Err:      errors.New("redirect"),
	}
}

func fmtError(err error) error {
	return errors.Join(errors.New("outer"), err)
}

type denyClient struct {
	calls int
}

func (c *denyClient) Do(*http.Request) (*http.Response, error) {
	c.calls++
	return nil, errors.New("network call")
}

type scriptClient struct {
	calls int
	fn    func(*http.Request) (*http.Response, error)
}

func (c *scriptClient) Do(req *http.Request) (*http.Response, error) {
	c.calls++
	return c.fn(req)
}

func setAWS(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIATESTSWALEKEY000001")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "swale-test-secret-value")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_REGION", testRegion)
	t.Setenv("AWS_DEFAULT_REGION", testRegion)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_SDK_LOAD_CONFIG", "")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
}

func openSession(t *testing.T, settings awsread.Settings) *awsread.Session {
	t.Helper()
	sess, err := awsread.Open(context.Background(), settings)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return sess
}

func xmlResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        http.StatusText(status),
		Header:        http.Header{"Content-Type": []string{"application/xml"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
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

func containsCall(calls []string, want string) bool {
	for _, call := range calls {
		if call == want {
			return true
		}
	}
	return false
}

func attr(res inventory.Resource, key string) string {
	return res.Attributes[key]
}

func dump(v any) string {
	return fmt.Sprintf("%#v", v)
}

func TestRequestAction(t *testing.T) {
	if requestAction(nil) != "" {
		t.Fatal("nil request returned an action")
	}
	query := &http.Request{URL: &url.URL{RawQuery: "Action=GetCallerIdentity"}}
	if got := requestAction(query); got != "GetCallerIdentity" {
		t.Fatalf("query action %q", got)
	}
	body := &http.Request{
		URL:  &url.URL{},
		Body: io.NopCloser(strings.NewReader("Action=ListRoles&Version=2010-05-08")),
	}
	if got := requestAction(body); got != "ListRoles" {
		t.Fatalf("body action %q", got)
	}
	noURL := &http.Request{Body: io.NopCloser(strings.NewReader("Action=GetRole"))}
	if got := requestAction(noURL); got != "GetRole" {
		t.Fatalf("body action without a URL %q", got)
	}
	empty := &http.Request{URL: &url.URL{}}
	if got := requestAction(empty); got != "" {
		t.Fatalf("empty action %q", got)
	}
	badRead := &http.Request{URL: &url.URL{}, Body: io.NopCloser(errReader{})}
	if requestAction(badRead) != "" {
		t.Fatal("a read error returned an action")
	}
	badQuery := &http.Request{URL: &url.URL{}, Body: io.NopCloser(strings.NewReader("%"))}
	if requestAction(badQuery) != "" {
		t.Fatal("a query error returned an action")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}
