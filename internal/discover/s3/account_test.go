package s3

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/s3control"
	s3controltypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"
	smithyendpoints "github.com/aws/smithy-go/endpoints"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

func TestDiscoverStoresMFADelete(t *testing.T) {
	cases := []struct {
		name string
		out  *awss3.GetBucketVersioningOutput
		want string
	}{
		{name: "enabled", out: &awss3.GetBucketVersioningOutput{Status: s3types.BucketVersioningStatusEnabled, MFADelete: s3types.MFADeleteStatusEnabled}, want: "Enabled"},
		{name: "disabled", out: &awss3.GetBucketVersioningOutput{Status: s3types.BucketVersioningStatusEnabled, MFADelete: s3types.MFADeleteStatusDisabled}, want: "Disabled"},
		{name: "absent", out: &awss3.GetBucketVersioningOutput{}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := withPol(polResult{err: apiError(codeNoPolicy)})
			fake.ver = map[string]verResult{"logs": {out: tc.out}}
			got, err := collect(context.Background(), fake, testAccount, testRegion)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Resources) != 1 {
				t.Fatalf("resources %#v", got.Resources)
			}
			value, ok := got.Resources[0].Attributes["mfa_delete"]
			if value != tc.want || ok != (tc.want != "") {
				t.Fatalf("mfa_delete %q present %v, want %q", value, ok, tc.want)
			}
		})
	}
}

func TestDiscoverAddsTheAccountPublicAccessBlock(t *testing.T) {
	fake := withPol(polResult{err: apiError(codeNoPolicy)})
	control := &fakeControl{out: &s3control.GetPublicAccessBlockOutput{
		PublicAccessBlockConfiguration: &s3controltypes.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(true),
			BlockPublicPolicy:     aws.Bool(false),
			RestrictPublicBuckets: aws.Bool(true),
		},
	}}
	got, err := discover(context.Background(), fake, control, "  "+testAccount+"  ", "  "+testRegion+"  ")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Resources) != 2 || got.Resources[0].Type != TypeBucket {
		t.Fatalf("resources %#v", got.Resources)
	}
	block := got.Resources[1]
	want := inventory.Resource{
		Type:    TypeAccountPublicAccessBlock,
		ID:      testAccount,
		Account: testAccount,
		Region:  testRegion,
		Managed: inventory.StatusUnknown,
		Attributes: map[string]string{
			"public_access_block":     "true",
			"block_public_acls":       "true",
			"ignore_public_acls":      "true",
			"block_public_policy":     "false",
			"restrict_public_buckets": "true",
		},
	}
	if dump(block) != dump(want) {
		t.Fatalf("account block\n got %s\nwant %s", dump(block), dump(want))
	}
	if len(control.accounts) != 1 || control.accounts[0] != testAccount {
		t.Fatalf("account IDs %q", control.accounts)
	}
}

func TestDiscoverAccountPublicAccessBlockAbsent(t *testing.T) {
	cases := []struct {
		name    string
		control *fakeControl
	}{
		{name: "no configuration error", control: &fakeControl{err: apiError(codeNoPublicAccess)}},
		{name: "nil configuration", control: &fakeControl{out: &s3control.GetPublicAccessBlockOutput{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := discover(context.Background(), &fakeS3{pages: []listPage{{}}}, tc.control, testAccount, testRegion)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Resources) != 1 {
				t.Fatalf("resources %#v", got.Resources)
			}
			block := got.Resources[0]
			if block.Type != TypeAccountPublicAccessBlock || block.ID != testAccount || block.Region != testRegion {
				t.Fatalf("identity %#v", block)
			}
			if block.Attributes != nil {
				t.Fatalf("absent block has attributes %#v", block.Attributes)
			}
		})
	}
}

func TestDiscoverAccountPublicAccessBlockFailures(t *testing.T) {
	ctx := context.Background()
	plain := errors.New("plain failure")
	cases := []struct {
		name    string
		control *fakeControl
		account string
		want    string
	}{
		{name: "empty account", control: &fakeControl{}, account: " ", want: "account is empty"},
		{name: "plain error", control: &fakeControl{err: plain}, account: testAccount, want: "plain failure"},
		{name: "api error", control: &fakeControl{err: apiError("AccessDenied")}, account: testAccount, want: "AccessDenied"},
		{name: "nil output", control: &fakeControl{nilOut: true}, account: testAccount, want: "returned no output"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := discover(ctx, &fakeS3{pages: []listPage{{}}}, tc.control, tc.account, testRegion)
			if err == nil || !strings.Contains(err.Error(), "read account public access block") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want text %q", err, tc.want)
			}
		})
	}
}

func TestDiscoverStopsBeforeTheAccountReadOnABucketError(t *testing.T) {
	plain := errors.New("list failed")
	control := &fakeControl{}
	_, err := discover(context.Background(), &fakeS3{listErr: plain}, control, testAccount, testRegion)
	if !errors.Is(err, plain) {
		t.Fatalf("list error %v", err)
	}
	if len(control.accounts) != 0 {
		t.Fatal("the account read ran after a bucket error")
	}
}

func TestNewAccountAPIUsesTheReadOnlySession(t *testing.T) {
	setAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", "")
	deny := &denyClient{}
	sess := openSession(t, awsread.Settings{HTTPClient: deny})
	client := newAccountAPI(sess).(*s3control.Client)
	if _, ok := client.Options().EndpointResolverV2.(customEndpoint); ok {
		t.Fatal("the default endpoint uses the custom endpoint resolver")
	}
	before := deny.calls
	_, err := client.PutPublicAccessBlock(context.Background(), &s3control.PutPublicAccessBlockInput{
		AccountId:                      aws.String(testAccount),
		PublicAccessBlockConfiguration: &s3controltypes.PublicAccessBlockConfiguration{},
	})
	if !errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("PutPublicAccessBlock error %v does not wrap %v", err, awsread.ErrNotReadOnly)
	}
	if deny.calls != before {
		t.Fatalf("PutPublicAccessBlock made %d network call(s)", deny.calls-before)
	}
	_, err = client.GetPublicAccessBlock(context.Background(), &s3control.GetPublicAccessBlockInput{AccountId: aws.String(testAccount)})
	if errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatal("GetPublicAccessBlock was refused")
	}
	if deny.calls == before {
		t.Fatal("GetPublicAccessBlock made no network call")
	}
}

func TestNewAccountAPIKeepsTheCustomEndpointHost(t *testing.T) {
	setAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", "https://127.0.0.1:9297")
	var hosts []string
	script := &scriptClient{fn: func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		body := "<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls></PublicAccessBlockConfiguration>"
		return xmlResponse(http.StatusOK, body), nil
	}}
	sess := openSession(t, awsread.Settings{HTTPClient: script})
	block, err := readAccountPublicAccess(context.Background(), newAccountAPI(sess), testAccount, testRegion)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0] != "127.0.0.1:9297" {
		t.Fatalf("hosts %q", hosts)
	}
	if block.Attributes["block_public_acls"] != "true" || block.Attributes["ignore_public_acls"] != "false" {
		t.Fatalf("block %#v", block.Attributes)
	}
}

func TestCustomEndpointRemovesOnlyTheAccountPrefix(t *testing.T) {
	ctx := context.Background()
	base := aws.String("https://127.0.0.1:9297")
	r := customEndpoint{next: s3control.NewDefaultEndpointResolverV2()}
	got, err := r.ResolveEndpoint(ctx, s3control.EndpointParameters{
		Region: aws.String(testRegion), Endpoint: base, AccountId: aws.String(testAccount), RequiresAccountId: aws.Bool(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.URI.Host != "127.0.0.1:9297" {
		t.Fatalf("host %q", got.URI.Host)
	}
	got, err = r.ResolveEndpoint(ctx, s3control.EndpointParameters{Region: aws.String(testRegion), Endpoint: base})
	if err != nil {
		t.Fatal(err)
	}
	if got.URI.Host != "127.0.0.1:9297" {
		t.Fatalf("host without an account %q", got.URI.Host)
	}
	_, err = r.ResolveEndpoint(ctx, s3control.EndpointParameters{})
	if err == nil {
		t.Fatal("a missing Region returned no error")
	}
	stub := customEndpoint{next: stubResolver{host: "999988887777.example.test"}}
	got, err = stub.ResolveEndpoint(ctx, s3control.EndpointParameters{AccountId: aws.String(testAccount)})
	if err != nil || got.URI.Host != "999988887777.example.test" {
		t.Fatalf("host %q error %v", got.URI.Host, err)
	}
}

type stubResolver struct {
	host string
}

func (s stubResolver) ResolveEndpoint(context.Context, s3control.EndpointParameters) (smithyendpoints.Endpoint, error) {
	var out smithyendpoints.Endpoint
	out.URI.Host = s.host
	return out, nil
}

type fakeControl struct {
	out      *s3control.GetPublicAccessBlockOutput
	err      error
	nilOut   bool
	accounts []string
}

func (f *fakeControl) GetPublicAccessBlock(_ context.Context, in *s3control.GetPublicAccessBlockInput, _ ...func(*s3control.Options)) (*s3control.GetPublicAccessBlockOutput, error) {
	f.accounts = append(f.accounts, aws.ToString(in.AccountId))
	if f.err != nil {
		return nil, f.err
	}
	if f.nilOut {
		return nil, nil
	}
	return f.out, nil
}
