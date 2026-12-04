package iam

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsiam "github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	testAccount = "111122223333"
	testRegion  = "us-east-1"
	trustApp    = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	trustBatch  = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ecs-tasks.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	docAllow    = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"*"}]}`
	docDeny     = `{"Version":"2012-10-17","Statement":[{"Effect":"Deny","Action":"iam:CreateUser","Resource":"*"}]}`
)

func TestNewAPIUsesTheReadOnlySession(t *testing.T) {
	setAWS(t)
	deny := &denyClient{}
	sess := openSession(t, awsread.Settings{HTTPClient: deny})
	client := newAPI(sess).(*awsiam.Client)
	_, err := client.CreateRole(context.Background(), &awsiam.CreateRoleInput{
		RoleName:                 aws.String("swale-app"),
		AssumeRolePolicyDocument: aws.String(trustApp),
	})
	if !errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("CreateRole error %v does not wrap %v", err, awsread.ErrNotReadOnly)
	}
	if deny.calls != 0 {
		t.Fatalf("CreateRole made %d network call(s)", deny.calls)
	}
}

func TestDiscoverRejectsBadInput(t *testing.T) {
	_, err := Discover(nil, nil)
	if !errors.Is(err, ErrNilSession) {
		t.Fatalf("nil session error %v", err)
	}
	_, err = Discover(nil, &awsread.Session{})
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("nil context error %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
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
	if !strings.Contains(err.Error(), "discover roles:") {
		t.Fatalf("error %q does not name discover roles", err)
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
	if !strings.Contains(err.Error(), "list roles") {
		t.Fatalf("error %q does not name list roles", err)
	}
}

func TestDiscoverRoles(t *testing.T) {
	encoded := urlEncode(docAllow)
	fake := &fakeIAM{
		pages: []rolePage{
			{
				roles: []iamtypes.Role{
					roleItem("swale-batch", "arn:aws:iam::111122223333:role/swale-batch", "/service-role/", "from-list"),
					roleItem("swale-linked", "arn:aws:iam::111122223333:role/aws-service-role/s3.amazonaws.com/swale-linked", "  /aws-service-role/s3.amazonaws.com/  ", encoded),
				},
				truncated: true,
				marker:    aws.String("page-2"),
			},
			{
				roles: []iamtypes.Role{
					roleItem("swale-app", "arn:aws:iam::111122223333:role/swale-app", "/", "from-list"),
					roleItem("plain-path", "arn:aws:iam::111122223333:role/plain-path", "/aws-service-role", trustBatch),
				},
			},
		},
		gets: map[string]getResult{
			"swale-batch": {role: &iamtypes.Role{AssumeRolePolicyDocument: aws.String(trustBatch)}},
			"swale-app":   {role: &iamtypes.Role{AssumeRolePolicyDocument: aws.String(urlEncode(trustApp))}},
			"plain-path":  {role: &iamtypes.Role{AssumeRolePolicyDocument: aws.String(trustBatch)}},
		},
		attached: map[string]*attachedState{
			"swale-batch": {pages: []policyPage{{}}},
			"swale-app": {
				pages: []policyPage{
					{
						items: []iamtypes.AttachedPolicy{
							{PolicyName: aws.String("swale-z"), PolicyArn: aws.String("arn:aws:iam::111122223333:policy/swale-z")},
						},
						truncated: true,
						marker:    aws.String("att-2"),
					},
					{
						items: []iamtypes.AttachedPolicy{
							{PolicyName: aws.String("swale-a"), PolicyArn: aws.String("arn:aws:iam::aws:policy/swale-a")},
						},
					},
				},
			},
			"plain-path": {pages: []policyPage{{}}},
		},
		inline: map[string]*inlineState{
			"swale-batch": {
				pages: []namePage{{
					names:     []string{"batch-inline"},
					truncated: false,
				}},
			},
			"swale-app": {
				pages: []namePage{
					{names: []string{"app-b"}, truncated: true, marker: aws.String("in-2")},
					{names: []string{"app-a"}},
				},
			},
			"plain-path": {pages: []namePage{{}}},
		},
		policies: map[string]managedPolicy{
			"arn:aws:iam::111122223333:policy/swale-z": {version: "v1", document: encoded},
			"arn:aws:iam::aws:policy/swale-a":          {version: "v2", document: docDeny},
		},
		inlineDocs: map[string]string{
			"swale-batch/batch-inline": docAllow,
			"swale-app/app-b":          urlEncode(docDeny),
			"swale-app/app-a":          docAllow,
		},
	}
	got, err := collect(context.Background(), fake, testAccount, "  "+testRegion+"  ")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(got.Resources) != 4 {
		t.Fatalf("role count %d, want 4", len(got.Resources))
	}
	names := []string{got.Resources[0].ID, got.Resources[1].ID, got.Resources[2].ID, got.Resources[3].ID}
	want := []string{"plain-path", "swale-app", "swale-batch", "swale-linked"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order %v, want %v", names, want)
		}
	}
	linked := got.Resources[3]
	if attr(linked, "out_of_scope") != "true" || attr(linked, "trust_policy") != docAllow || attr(linked, "attached_policy_count") != "" || attr(linked, "inline_policy_count") != "" {
		t.Fatalf("service-linked role %#v", linked)
	}
	if linked.Type != TypeRole || linked.Account != testAccount || linked.Region != testRegion || linked.Managed != inventory.StatusUnknown {
		t.Fatalf("identity %#v", linked)
	}
	if !strings.HasPrefix(attr(linked, "path"), serviceLinkedPrefix) {
		t.Fatalf("path %q", attr(linked, "path"))
	}
	app := got.Resources[1]
	if attr(app, "out_of_scope") != "false" || attr(app, "trust_policy") != trustApp {
		t.Fatalf("app trust %#v", app.Attributes)
	}
	if attr(app, "attached_policy_count") != "2" || attr(app, "attached_policy_1_name") != "swale-a" || attr(app, "attached_policy_2_name") != "swale-z" {
		t.Fatalf("attached %#v", app.Attributes)
	}
	if attr(app, "attached_policy_1_document") != docDeny || attr(app, "attached_policy_2_document") != docAllow {
		t.Fatalf("attached documents %#v", app.Attributes)
	}
	if attr(app, "inline_policy_count") != "2" || attr(app, "inline_policy_1_name") != "app-a" || attr(app, "inline_policy_2_name") != "app-b" {
		t.Fatalf("inline %#v", app.Attributes)
	}
	if attr(app, "inline_policy_1_document") != docAllow || attr(app, "inline_policy_2_document") != docDeny {
		t.Fatalf("inline documents %#v", app.Attributes)
	}
	batch := got.Resources[2]
	if attr(batch, "out_of_scope") != "false" || attr(batch, "attached_policy_count") != "0" || attr(batch, "inline_policy_count") != "1" || attr(batch, "inline_policy_1_document") != docAllow {
		t.Fatalf("batch %#v", batch.Attributes)
	}
	if attr(batch, "trust_policy") != trustBatch {
		t.Fatalf("batch trust %s", attr(batch, "trust_policy"))
	}
	plain := got.Resources[0]
	if attr(plain, "out_of_scope") != "false" || attr(plain, "path") != "/aws-service-role" {
		t.Fatalf("plain path %#v", plain.Attributes)
	}
	for _, call := range fake.calls {
		if strings.Contains(call, "swale-linked") && !strings.HasPrefix(call, "ListRoles") {
			t.Fatalf("service-linked role had a policy read: %s", call)
		}
	}
}

func TestDiscoverListFailures(t *testing.T) {
	ctx := context.Background()
	_, err := collect(ctx, &fakeIAM{}, testAccount, " ")
	if !errors.Is(err, errEmptyRegion) {
		t.Fatalf("empty region error %v", err)
	}
	listErr := errors.New("list failed")
	_, err = collect(ctx, &fakeIAM{listErr: listErr}, testAccount, testRegion)
	if !errors.Is(err, listErr) {
		t.Fatalf("list error %v", err)
	}
	_, err = collect(ctx, &fakeIAM{nilList: true}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "no output") {
		t.Fatalf("nil list error %v", err)
	}
	_, err = collect(ctx, &fakeIAM{pages: []rolePage{{truncated: true, marker: aws.String("  ")}}}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "page marker is empty") {
		t.Fatalf("empty marker error %v", err)
	}
	_, err = collect(ctx, &fakeIAM{pages: []rolePage{
		{truncated: true, marker: aws.String("again")},
		{truncated: true, marker: aws.String("again")},
	}}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "page marker repeats") {
		t.Fatalf("repeat marker error %v", err)
	}
}

func TestDiscoverRoleIdentityFailures(t *testing.T) {
	ctx := context.Background()
	_, err := collect(ctx, &fakeIAM{pages: []rolePage{{roles: []iamtypes.Role{{}}}}}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "role name is empty") {
		t.Fatalf("empty name error %v", err)
	}
	_, err = collect(ctx, &fakeIAM{pages: []rolePage{{roles: []iamtypes.Role{
		roleItem("app", "  ", "/", trustApp),
	}}}}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "ARN is empty") {
		t.Fatalf("empty ARN error %v", err)
	}
	_, err = collect(ctx, &fakeIAM{pages: []rolePage{{roles: []iamtypes.Role{
		roleItem("linked", "arn:aws:iam::111122223333:role/aws-service-role/s3.amazonaws.com/linked", "/aws-service-role/s3.amazonaws.com/", "%"),
	}}}}, testAccount, testRegion)
	if err == nil || !strings.Contains(err.Error(), "decode policy document") {
		t.Fatalf("bad trust error %v", err)
	}
	got, err := collect(ctx, &fakeIAM{pages: []rolePage{{roles: []iamtypes.Role{
		roleItem("linked", "arn:aws:iam::111122223333:role/aws-service-role/s3.amazonaws.com/linked", "/aws-service-role/s3.amazonaws.com/", "  "),
	}}}}, testAccount, testRegion)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Resources) != 1 || attr(got.Resources[0], "out_of_scope") != "true" || attr(got.Resources[0], "trust_policy") != "" {
		t.Fatalf("empty service-linked trust %#v", got.Resources)
	}
}

func TestDiscoverTrustFailures(t *testing.T) {
	ctx := context.Background()
	readErr := errors.New("get failed")
	cases := []struct {
		name string
		get  getResult
		want string
	}{
		{name: "error", get: getResult{err: readErr}, want: "read role"},
		{name: "nil output", get: getResult{nilOut: true}, want: "no output"},
		{name: "nil role", get: getResult{role: nil}, want: "no output"},
		{name: "bad document", get: getResult{role: &iamtypes.Role{AssumeRolePolicyDocument: aws.String("%")}}, want: "decode policy document"},
		{name: "empty document", get: getResult{role: &iamtypes.Role{AssumeRolePolicyDocument: aws.String("  ")}}, want: "trust policy is empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := inScopeFake()
			fake.gets["app"] = tc.get
			_, err := collect(ctx, fake, testAccount, testRegion)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want text %q", err, tc.want)
			}
		})
	}
}

func TestDiscoverAttachedFailures(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		edit func(*fakeIAM)
		want string
	}{
		{name: "list error", edit: func(f *fakeIAM) { f.attached["app"].err = errors.New("list") }, want: "list attached policies"},
		{name: "nil list", edit: func(f *fakeIAM) { f.attached["app"].nilOut = true }, want: "no output"},
		{name: "empty marker", edit: func(f *fakeIAM) {
			f.attached["app"].pages = []policyPage{{truncated: true, marker: aws.String("")}}
		}, want: "page marker is empty"},
		{name: "repeat marker", edit: func(f *fakeIAM) {
			f.attached["app"].pages = []policyPage{
				{truncated: true, marker: aws.String("again")},
				{truncated: true, marker: aws.String("again")},
			}
		}, want: "page marker repeats"},
		{name: "empty policy name", edit: func(f *fakeIAM) {
			f.attached["app"].pages = []policyPage{{items: []iamtypes.AttachedPolicy{{PolicyArn: aws.String("arn:aws:iam::111122223333:policy/a")}}}}
		}, want: "policy name is empty"},
		{name: "empty policy ARN", edit: func(f *fakeIAM) {
			f.attached["app"].pages = []policyPage{{items: []iamtypes.AttachedPolicy{{PolicyName: aws.String("a")}}}}
		}, want: "ARN is empty"},
		{name: "get policy error", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{err: errors.New("get")}
		}, want: "read policy"},
		{name: "nil policy", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{nilOut: true}
		}, want: "no output"},
		{name: "nil policy body", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{nilPolicy: true}
		}, want: "no output"},
		{name: "empty version", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{version: "  ", document: docAllow}
		}, want: "version is empty"},
		{name: "version error", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{version: "v1", versionErr: errors.New("version")}
		}, want: "read policy version"},
		{name: "nil version", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{version: "v1", versionNil: true}
		}, want: "no output"},
		{name: "bad version document", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{version: "v1", document: "%"}
		}, want: "decode policy document"},
		{name: "empty version document", edit: func(f *fakeIAM) {
			f.policies["arn:aws:iam::111122223333:policy/a"] = managedPolicy{version: "v1", document: "   "}
		}, want: "document is empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := inScopeFake()
			tc.edit(fake)
			_, err := collect(ctx, fake, testAccount, testRegion)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want text %q", err, tc.want)
			}
		})
	}
}

func TestDiscoverInlineFailures(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		edit func(*fakeIAM)
		want string
	}{
		{name: "list error", edit: func(f *fakeIAM) { f.inline["app"].err = errors.New("list") }, want: "list inline policies"},
		{name: "nil list", edit: func(f *fakeIAM) { f.inline["app"].nilOut = true }, want: "no output"},
		{name: "empty marker", edit: func(f *fakeIAM) {
			f.inline["app"].pages = []namePage{{truncated: true}}
		}, want: "page marker is empty"},
		{name: "repeat marker", edit: func(f *fakeIAM) {
			f.inline["app"].pages = []namePage{
				{truncated: true, marker: aws.String("again")},
				{truncated: true, marker: aws.String("again")},
			}
		}, want: "page marker repeats"},
		{name: "empty name", edit: func(f *fakeIAM) {
			f.inline["app"].pages = []namePage{{names: []string{"  "}}}
		}, want: "inline policy name is empty"},
		{name: "get error", edit: func(f *fakeIAM) { f.inlineErr = errors.New("get") }, want: "read inline policy"},
		{name: "nil document output", edit: func(f *fakeIAM) { f.inlineNil = true }, want: "no output"},
		{name: "bad document", edit: func(f *fakeIAM) { f.inlineDocs["app/inline"] = "%" }, want: "decode policy document"},
		{name: "empty document", edit: func(f *fakeIAM) { f.inlineDocs["app/inline"] = "  " }, want: "document is empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := inScopeFake()
			tc.edit(fake)
			_, err := collect(ctx, fake, testAccount, testRegion)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want text %q", err, tc.want)
			}
		})
	}
}

func TestDecodeDocument(t *testing.T) {
	got, err := decodeDocument("  ")
	if err != nil || got != "" {
		t.Fatalf("blank document %q %v", got, err)
	}
	got, err = decodeDocument(docAllow)
	if err != nil || got != docAllow {
		t.Fatalf("plain document %q %v", got, err)
	}
	got, err = decodeDocument(urlEncode(docAllow))
	if err != nil || got != docAllow {
		t.Fatalf("encoded document %q %v", got, err)
	}
	if _, err = decodeDocument("%"); err == nil {
		t.Fatal("bad encoding returned no error")
	}
}

func inScopeFake() *fakeIAM {
	return &fakeIAM{
		pages: []rolePage{{roles: []iamtypes.Role{
			roleItem("app", "arn:aws:iam::111122223333:role/app", "/", trustApp),
		}}},
		gets: map[string]getResult{
			"app": {role: &iamtypes.Role{AssumeRolePolicyDocument: aws.String(trustApp)}},
		},
		attached: map[string]*attachedState{
			"app": {pages: []policyPage{{items: []iamtypes.AttachedPolicy{
				{PolicyName: aws.String("a"), PolicyArn: aws.String("arn:aws:iam::111122223333:policy/a")},
			}}}},
		},
		inline: map[string]*inlineState{
			"app": {pages: []namePage{{names: []string{"inline"}}}},
		},
		policies: map[string]managedPolicy{
			"arn:aws:iam::111122223333:policy/a": {version: "v1", document: docAllow},
		},
		inlineDocs: map[string]string{"app/inline": docDeny},
	}
}

func roleItem(name, arn, path, trust string) iamtypes.Role {
	return iamtypes.Role{
		RoleName:                 aws.String(name),
		Arn:                      aws.String(arn),
		Path:                     aws.String(path),
		AssumeRolePolicyDocument: aws.String(trust),
	}
}

func attr(res inventory.Resource, key string) string {
	return res.Attributes[key]
}

func urlEncode(raw string) string {
	return url.QueryEscape(raw)
}

type rolePage struct {
	roles     []iamtypes.Role
	truncated bool
	marker    *string
}

type policyPage struct {
	items     []iamtypes.AttachedPolicy
	truncated bool
	marker    *string
}

type namePage struct {
	names     []string
	truncated bool
	marker    *string
}

type getResult struct {
	role   *iamtypes.Role
	err    error
	nilOut bool
}

type attachedState struct {
	pages  []policyPage
	n      int
	err    error
	nilOut bool
}

type inlineState struct {
	pages  []namePage
	n      int
	err    error
	nilOut bool
}

type managedPolicy struct {
	version     string
	document    string
	err         error
	nilOut      bool
	nilPolicy   bool
	versionErr  error
	versionNil  bool
	nilDocument bool
}

type fakeIAM struct {
	pages      []rolePage
	n          int
	listErr    error
	nilList    bool
	gets       map[string]getResult
	attached   map[string]*attachedState
	inline     map[string]*inlineState
	policies   map[string]managedPolicy
	inlineDocs map[string]string
	inlineErr  error
	inlineNil  bool
	calls      []string
}

func (f *fakeIAM) ListRoles(context.Context, *awsiam.ListRolesInput, ...func(*awsiam.Options)) (*awsiam.ListRolesOutput, error) {
	f.calls = append(f.calls, "ListRoles")
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.nilList {
		return nil, nil
	}
	if f.n >= len(f.pages) {
		return nil, errors.New("unexpected role page")
	}
	page := f.pages[f.n]
	f.n++
	return &awsiam.ListRolesOutput{Roles: page.roles, IsTruncated: page.truncated, Marker: page.marker}, nil
}

func (f *fakeIAM) GetRole(_ context.Context, in *awsiam.GetRoleInput, _ ...func(*awsiam.Options)) (*awsiam.GetRoleOutput, error) {
	name := aws.ToString(in.RoleName)
	f.calls = append(f.calls, "GetRole:"+name)
	item, ok := f.gets[name]
	if !ok {
		return nil, errors.New("unexpected get role " + name)
	}
	if item.err != nil {
		return nil, item.err
	}
	if item.nilOut {
		return nil, nil
	}
	if item.role == nil {
		return &awsiam.GetRoleOutput{}, nil
	}
	return &awsiam.GetRoleOutput{Role: item.role}, nil
}

func (f *fakeIAM) ListAttachedRolePolicies(_ context.Context, in *awsiam.ListAttachedRolePoliciesInput, _ ...func(*awsiam.Options)) (*awsiam.ListAttachedRolePoliciesOutput, error) {
	name := aws.ToString(in.RoleName)
	f.calls = append(f.calls, "ListAttachedRolePolicies:"+name)
	state, ok := f.attached[name]
	if !ok {
		return nil, errors.New("unexpected attached list " + name)
	}
	if state.err != nil {
		return nil, state.err
	}
	if state.nilOut {
		return nil, nil
	}
	if state.n >= len(state.pages) {
		return nil, errors.New("unexpected attached page")
	}
	page := state.pages[state.n]
	state.n++
	return &awsiam.ListAttachedRolePoliciesOutput{
		AttachedPolicies: page.items,
		IsTruncated:      page.truncated,
		Marker:           page.marker,
	}, nil
}

func (f *fakeIAM) GetPolicy(_ context.Context, in *awsiam.GetPolicyInput, _ ...func(*awsiam.Options)) (*awsiam.GetPolicyOutput, error) {
	arn := aws.ToString(in.PolicyArn)
	f.calls = append(f.calls, "GetPolicy:"+arn)
	item, ok := f.policies[arn]
	if !ok {
		return nil, errors.New("unexpected get policy " + arn)
	}
	if item.err != nil {
		return nil, item.err
	}
	if item.nilOut {
		return nil, nil
	}
	if item.nilPolicy {
		return &awsiam.GetPolicyOutput{}, nil
	}
	return &awsiam.GetPolicyOutput{Policy: &iamtypes.Policy{
		Arn:              aws.String(arn),
		DefaultVersionId: aws.String(item.version),
	}}, nil
}

func (f *fakeIAM) GetPolicyVersion(_ context.Context, in *awsiam.GetPolicyVersionInput, _ ...func(*awsiam.Options)) (*awsiam.GetPolicyVersionOutput, error) {
	arn := aws.ToString(in.PolicyArn)
	f.calls = append(f.calls, "GetPolicyVersion:"+arn)
	item, ok := f.policies[arn]
	if !ok {
		return nil, errors.New("unexpected policy version " + arn)
	}
	if item.versionErr != nil {
		return nil, item.versionErr
	}
	if item.versionNil {
		return nil, nil
	}
	if item.nilDocument {
		return &awsiam.GetPolicyVersionOutput{PolicyVersion: &iamtypes.PolicyVersion{}}, nil
	}
	return &awsiam.GetPolicyVersionOutput{PolicyVersion: &iamtypes.PolicyVersion{
		Document:  aws.String(item.document),
		VersionId: in.VersionId,
	}}, nil
}

func (f *fakeIAM) ListRolePolicies(_ context.Context, in *awsiam.ListRolePoliciesInput, _ ...func(*awsiam.Options)) (*awsiam.ListRolePoliciesOutput, error) {
	name := aws.ToString(in.RoleName)
	f.calls = append(f.calls, "ListRolePolicies:"+name)
	state, ok := f.inline[name]
	if !ok {
		return nil, errors.New("unexpected inline list " + name)
	}
	if state.err != nil {
		return nil, state.err
	}
	if state.nilOut {
		return nil, nil
	}
	if state.n >= len(state.pages) {
		return nil, errors.New("unexpected inline page")
	}
	page := state.pages[state.n]
	state.n++
	return &awsiam.ListRolePoliciesOutput{
		PolicyNames: page.names,
		IsTruncated: page.truncated,
		Marker:      page.marker,
	}, nil
}

func (f *fakeIAM) GetRolePolicy(_ context.Context, in *awsiam.GetRolePolicyInput, _ ...func(*awsiam.Options)) (*awsiam.GetRolePolicyOutput, error) {
	roleName := aws.ToString(in.RoleName)
	policyName := aws.ToString(in.PolicyName)
	f.calls = append(f.calls, "GetRolePolicy:"+roleName+"/"+policyName)
	if f.inlineErr != nil {
		return nil, f.inlineErr
	}
	if f.inlineNil {
		return nil, nil
	}
	doc, ok := f.inlineDocs[roleName+"/"+policyName]
	if !ok {
		return nil, errors.New("unexpected inline policy " + roleName + "/" + policyName)
	}
	return &awsiam.GetRolePolicyOutput{
		RoleName:       aws.String(roleName),
		PolicyName:     aws.String(policyName),
		PolicyDocument: aws.String(doc),
	}, nil
}

type denyClient struct {
	calls int
}

func (c *denyClient) Do(*http.Request) (*http.Response, error) {
	c.calls++
	return nil, errors.New("network call")
}

type scriptClient struct {
	fn func(*http.Request) (*http.Response, error)
}

func (c *scriptClient) Do(req *http.Request) (*http.Response, error) {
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
		Header:        http.Header{"Content-Type": []string{"text/xml"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func requestAction(req *http.Request) string {
	if req == nil || req.URL == nil || req.Body == nil {
		if req != nil && req.URL != nil {
			return req.URL.Query().Get("Action")
		}
		return ""
	}
	if action := req.URL.Query().Get("Action"); action != "" {
		return action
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
