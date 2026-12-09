package rds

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
	awsrds "github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	testAccount = "111122223333"
	testRegion  = "us-east-1"

	masterPassword = "rds-master-password-swale-32"
	secretARN      = "arn:aws:secretsmanager:us-east-1:111122223333:secret:rds-master-32-QrStUv"
	secretKMS      = "arn:aws:kms:us-east-1:111122223333:key/22222222-2222-2222-2222-222222222222"
	storageKMS     = "arn:aws:kms:us-east-1:111122223333:key/11111111-1111-1111-1111-111111111111"
	arnAPI         = "arn:aws:rds:us-east-1:111122223333:db:api"
	arnDBGroup     = "arn:aws:rds:us-east-1:111122223333:subgrp:db"
)

var (
	errAPI = errors.New("api failed")
	errNil = errors.New("nil output")
)

func TestDiscoverReadsEveryPage(t *testing.T) {
	client := happyClient()
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	want := []inventory.Resource{
		resource(TypeDBInstance, "api", arnAPI, map[string]string{"Empty": "", "Name": "api"}, map[string]string{
			"allocated_storage":                   "20",
			"auto_minor_version_upgrade":          "false",
			"backup_retention_period":             "7",
			"iam_database_authentication_enabled": "true",
			"class":                               "db.t3.micro",
			"copy_tags_to_snapshot":               "true",
			"db_subnet_group":                     "db",
			"deletion_protection":                 "true",
			"endpoint_address":                    "api.example.local",
			"endpoint_port":                       "5432",
			"engine":                              "postgres",
			"engine_version":                      "16.3",
			"kms_key_id":                          storageKMS,
			"master_user_secret_status":           "rotating",
			"master_username":                     "app",
			"publicly_accessible":                 "true",
			"read_replica_source":                 "primary",
			"read_replica_source_cluster":         "aurora-primary",
			"security_group_1":                    "sg-1",
			"security_group_2":                    "sg-2",
			"security_group_count":                "2",
			"status":                              "available",
			"storage_encrypted":                   "false",
		}, []inventory.Link{
			{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-1"},
			{Relation: network.RelationUses, TargetType: TypeDBSubnetGroup, TargetID: "db"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
		}),
		resource(TypeDBInstance, "empty", "arn:aws:rds:us-east-1:111122223333:db:empty", nil, nil, nil),
		resource(TypeDBInstance, "logs", "arn:aws:rds:us-east-1:111122223333:db:logs", nil, nil, nil),
		resource(TypeDBSubnetGroup, "app", "arn:aws:rds:us-east-1:111122223333:subgrp:app", nil, nil, nil),
		resource(TypeDBSubnetGroup, "db", arnDBGroup, nil, map[string]string{
			"description": "application",
			"status":      "Complete",
		}, []inventory.Link{
			{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-1"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
		}),
	}
	if len(got) != len(want) {
		t.Fatalf("got %d resources, want %d\n%v", len(got), len(want), ids(got))
	}
	for i := range want {
		if !sameResource(got[i], want[i]) {
			t.Fatalf("resource %d\ngot:  %#v\nwant: %#v", i, got[i], want[i])
		}
	}
	text := inventoryJSON(t, got)
	for _, secret := range []string{masterPassword, secretARN, secretKMS} {
		if strings.Contains(text, secret) {
			t.Fatalf("inventory JSON contains %q", secret)
		}
	}
	if !strings.Contains(text, storageKMS) || !strings.Contains(text, "rotating") {
		t.Fatalf("inventory JSON is missing the storage key or the secret status\n%s", text)
	}
	wantCalls := []string{
		"DescribeDBInstances", "DescribeDBInstances",
		"DescribeDBSubnetGroups", "DescribeDBSubnetGroups",
	}
	if strings.Join(client.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
}

func TestMasterPasswordStaysOutOfInventoryJSON(t *testing.T) {
	client := &fakeRDS{
		instances: [][]rdstypes.DBInstance{{apiInstance()}},
		groups:    [][]rdstypes.DBSubnetGroup{nil},
	}
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	text := inventoryJSON(t, got)
	for _, secret := range []string{masterPassword, secretARN, secretKMS} {
		if strings.Contains(text, secret) {
			t.Fatalf("inventory JSON contains %q\n%s", secret, text)
		}
	}
	db := resourceByID(t, got, "api")
	if db.Attributes["master_user_secret_status"] != "rotating" || db.Attributes["master_username"] != "app" {
		t.Fatalf("attributes %#v", db.Attributes)
	}
	if _, ok := db.Attributes["master_user_password"]; ok {
		t.Fatal("inventory has a master password attribute")
	}
}

func TestCollectFailures(t *testing.T) {
	cases := []struct {
		op   string
		mode string
		text string
	}{
		{"DescribeDBInstances", "error", "describe db instances"},
		{"DescribeDBSubnetGroups", "error", "describe db subnet groups"},
		{"DescribeDBInstances", "nil", "describe db instances returned no output"},
		{"DescribeDBSubnetGroups", "nil", "describe db subnet groups returned no output"},
		{"DescribeDBInstances", "repeat", "page token repeats"},
		{"DescribeDBSubnetGroups", "repeat", "page token repeats"},
	}
	for _, tc := range cases {
		t.Run(tc.mode+" "+tc.op, func(t *testing.T) {
			client := &fakeRDS{}
			switch tc.mode {
			case "error":
				client.errOp = tc.op
			case "nil":
				client.nilOp = tc.op
			case "repeat":
				client.repeatOp = tc.op
			}
			got, err := collect(context.Background(), client, testAccount, testRegion)
			if tc.mode == "error" && !errors.Is(err, errAPI) {
				t.Fatalf("collect error %v does not wrap %v", err, errAPI)
			}
			if err == nil || !strings.Contains(err.Error(), tc.text) || got != nil {
				t.Fatalf("collect error %q resources %#v", err, got)
			}
		})
	}
}

func TestCollectEmptyAccount(t *testing.T) {
	client := &fakeRDS{empty: true}
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("resources %#v, want an empty list", got)
	}
}

func TestCollectEmptyRegion(t *testing.T) {
	_, err := collect(context.Background(), &fakeRDS{}, testAccount, " ")
	if !errors.Is(err, errEmptyRegion) {
		t.Fatalf("collect error %v", err)
	}
}

func TestDiscoverRejectsBadInput(t *testing.T) {
	_, err := Discover(context.Background(), nil)
	if !errors.Is(err, ErrNilSession) || !strings.HasPrefix(err.Error(), "discover databases:") {
		t.Fatalf("Discover error %v", err)
	}
	_, err = Discover(nil, &awsread.Session{})
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("Discover error %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Discover(canceled, &awsread.Session{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Discover error %v", err)
	}
}

func TestDiscoverReturnsCallerError(t *testing.T) {
	setAWS(t)
	_, err := Discover(context.Background(), openSession(t, awsread.Settings{HTTPClient: &denyClient{}}))
	if err == nil || !strings.Contains(err.Error(), "get caller identity") {
		t.Fatalf("Discover error %v", err)
	}
}

func TestDiscoverReturnsListErrorFromTheSession(t *testing.T) {
	setAWS(t)
	sess := openSession(t, awsread.Settings{HTTPClient: &scriptClient{fn: func(req *http.Request) (*http.Response, error) {
		if requestAction(req) == "GetCallerIdentity" {
			body := "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>" + testAccount + "</Account><Arn>arn:aws:iam::" + testAccount + ":user/discovery</Arn><UserId>AIDATEST</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"
			return xmlResponse(body), nil
		}
		return nil, errAPI
	}}})
	got, err := Discover(context.Background(), sess)
	if err == nil || !strings.Contains(err.Error(), "describe db instances") || got != nil {
		t.Fatalf("Discover error %v resources %#v", err, got)
	}
}

func TestNewAPIRefusesCreateDBInstance(t *testing.T) {
	setAWS(t)
	deny := &denyClient{}
	client := newAPI(openSession(t, awsread.Settings{HTTPClient: deny})).(*awsrds.Client)
	_, err := client.CreateDBInstance(context.Background(), &awsrds.CreateDBInstanceInput{
		DBInstanceIdentifier: aws.String("api"),
		DBInstanceClass:      aws.String("db.t3.micro"),
		Engine:               aws.String("postgres"),
	})
	if !errors.Is(err, awsread.ErrNotReadOnly) || deny.calls != 0 {
		t.Fatalf("CreateDBInstance error %v calls %d", err, deny.calls)
	}
	_, err = client.DescribeDBInstances(context.Background(), &awsrds.DescribeDBInstancesInput{})
	if errors.Is(err, awsread.ErrNotReadOnly) || deny.calls == 0 {
		t.Fatalf("DescribeDBInstances error %v calls %d", err, deny.calls)
	}
}

func happyClient() *fakeRDS {
	return &fakeRDS{
		instances: [][]rdstypes.DBInstance{
			{
				apiInstance(),
				{DBInstanceIdentifier: aws.String("api"), DBInstanceArn: aws.String(arnAPI)},
				{DBInstanceIdentifier: aws.String(" ")},
				{DBInstanceIdentifier: aws.String("empty"), DBSubnetGroup: &rdstypes.DBSubnetGroup{}},
			},
			{
				{DBInstanceIdentifier: aws.String("logs")},
			},
		},
		groups: [][]rdstypes.DBSubnetGroup{
			{
				{
					DBSubnetGroupName:        aws.String("db"),
					DBSubnetGroupArn:         aws.String(arnDBGroup),
					DBSubnetGroupDescription: aws.String("application"),
					SubnetGroupStatus:        aws.String("Complete"),
					VpcId:                    aws.String("vpc-1"),
					Subnets: []rdstypes.Subnet{
						{SubnetIdentifier: aws.String("subnet-b")},
						{SubnetIdentifier: aws.String("")},
						{SubnetIdentifier: aws.String("subnet-a")},
						{SubnetIdentifier: aws.String(" subnet-a ")},
					},
				},
				{DBSubnetGroupName: aws.String("db")},
				{DBSubnetGroupName: aws.String(" ")},
			},
			{
				{DBSubnetGroupName: aws.String("app")},
			},
		},
	}
}

func apiInstance() rdstypes.DBInstance {
	return rdstypes.DBInstance{
		DBInstanceIdentifier:                  aws.String("api"),
		DBInstanceArn:                         aws.String(arnAPI),
		DBInstanceClass:                       aws.String("db.t3.micro"),
		Engine:                                aws.String("postgres"),
		EngineVersion:                         aws.String("16.3"),
		DBInstanceStatus:                      aws.String("available"),
		MasterUsername:                        aws.String("app"),
		AllocatedStorage:                      aws.Int32(20),
		BackupRetentionPeriod:                 aws.Int32(7),
		PubliclyAccessible:                    aws.Bool(true),
		StorageEncrypted:                      aws.Bool(false),
		DeletionProtection:                    aws.Bool(true),
		AutoMinorVersionUpgrade:               aws.Bool(false),
		IAMDatabaseAuthenticationEnabled:      aws.Bool(true),
		CopyTagsToSnapshot:                    aws.Bool(true),
		ReadReplicaSourceDBInstanceIdentifier: aws.String(" primary "),
		ReadReplicaSourceDBClusterIdentifier:  aws.String(" aurora-primary "),
		KmsKeyId:                              aws.String(storageKMS),
		Endpoint: &rdstypes.Endpoint{
			Address: aws.String("api.example.local"),
			Port:    aws.Int32(5432),
		},
		DBSubnetGroup: &rdstypes.DBSubnetGroup{
			DBSubnetGroupName: aws.String("db"),
			VpcId:             aws.String("vpc-1"),
			Subnets: []rdstypes.Subnet{
				{SubnetIdentifier: aws.String("subnet-b")},
				{SubnetIdentifier: aws.String("")},
				{SubnetIdentifier: aws.String("subnet-a")},
				{SubnetIdentifier: aws.String("subnet-a")},
			},
		},
		VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
			{VpcSecurityGroupId: aws.String("sg-2")},
			{VpcSecurityGroupId: aws.String("")},
			{VpcSecurityGroupId: aws.String("sg-1")},
			{VpcSecurityGroupId: aws.String("sg-1")},
		},
		MasterUserSecret: &rdstypes.MasterUserSecret{
			SecretArn:    aws.String(secretARN),
			SecretStatus: aws.String("rotating"),
			KmsKeyId:     aws.String(secretKMS),
		},
		PendingModifiedValues: &rdstypes.PendingModifiedValues{
			MasterUserPassword: aws.String(masterPassword),
		},
		TagList: []rdstypes.Tag{
			{Key: aws.String(""), Value: aws.String("skip")},
			{Key: aws.String("Name"), Value: aws.String("api")},
			{Key: aws.String("Empty")},
		},
	}
}

func resource(resType, id, arn string, tags, attrs map[string]string, links []inventory.Link) inventory.Resource {
	return inventory.Resource{
		Type: resType, ID: id, ARN: arn, Account: testAccount, Region: testRegion,
		Managed: inventory.StatusUnknown, Tags: tags, Attributes: attrs, Links: links,
	}
}

func sameResource(got, want inventory.Resource) bool {
	if got.Type != want.Type || got.ID != want.ID || got.ARN != want.ARN || got.Account != want.Account || got.Region != want.Region || got.Managed != want.Managed {
		return false
	}
	if len(got.Tags) != len(want.Tags) || len(got.Attributes) != len(want.Attributes) || len(got.Links) != len(want.Links) {
		return false
	}
	for key, value := range want.Tags {
		if got.Tags[key] != value {
			return false
		}
	}
	for key, value := range want.Attributes {
		if got.Attributes[key] != value {
			return false
		}
	}
	for i := range want.Links {
		if got.Links[i] != want.Links[i] {
			return false
		}
	}
	return true
}

func inventoryJSON(t *testing.T, resources []inventory.Resource) string {
	t.Helper()
	var buf bytes.Buffer
	if err := inventory.Encode(&buf, inventory.Inventory{Resources: resources}); err != nil {
		t.Fatalf("Encode: unexpected error: %v", err)
	}
	text := buf.String()
	decoded, err := inventory.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Decode: unexpected error: %v", err)
	}
	if len(decoded.Resources) != len(resources) {
		t.Fatalf("round trip length %d, want %d", len(decoded.Resources), len(resources))
	}
	return text
}

func resourceByID(t *testing.T, resources []inventory.Resource, id string) inventory.Resource {
	t.Helper()
	for _, res := range resources {
		if res.ID == id {
			return res
		}
	}
	t.Fatalf("resource %s is missing", id)
	return inventory.Resource{}
}

func ids(resources []inventory.Resource) []string {
	out := make([]string, 0, len(resources))
	for _, res := range resources {
		out = append(out, res.Type+"/"+res.ID)
	}
	return out
}

type fakeRDS struct {
	calls     []string
	errOp     string
	nilOp     string
	repeatOp  string
	empty     bool
	instances [][]rdstypes.DBInstance
	instPage  int
	groups    [][]rdstypes.DBSubnetGroup
	groupPage int
}

func (f *fakeRDS) gate(op string) error {
	f.calls = append(f.calls, op)
	if f.errOp == op {
		return errAPI
	}
	if f.nilOp == op {
		return errNil
	}
	return nil
}

func (f *fakeRDS) marker(op string, idx, n int) *string {
	if f.repeatOp == op {
		return aws.String("again")
	}
	if idx+1 < n {
		return aws.String("page-2")
	}
	return nil
}

func (f *fakeRDS) DescribeDBInstances(context.Context, *awsrds.DescribeDBInstancesInput, ...func(*awsrds.Options)) (*awsrds.DescribeDBInstancesOutput, error) {
	if err := f.gate("DescribeDBInstances"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	pages := f.instances
	if pages == nil {
		if f.empty {
			pages = [][]rdstypes.DBInstance{nil}
		} else {
			pages = [][]rdstypes.DBInstance{{{DBInstanceIdentifier: aws.String("api"), DBInstanceStatus: aws.String("available")}}}
		}
	}
	idx := f.instPage
	f.instPage++
	var items []rdstypes.DBInstance
	if idx < len(pages) {
		items = pages[idx]
	}
	return &awsrds.DescribeDBInstancesOutput{DBInstances: items, Marker: f.marker("DescribeDBInstances", idx, len(pages))}, nil
}

func (f *fakeRDS) DescribeDBSubnetGroups(context.Context, *awsrds.DescribeDBSubnetGroupsInput, ...func(*awsrds.Options)) (*awsrds.DescribeDBSubnetGroupsOutput, error) {
	if err := f.gate("DescribeDBSubnetGroups"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	pages := f.groups
	if pages == nil {
		if f.empty {
			pages = [][]rdstypes.DBSubnetGroup{nil}
		} else {
			pages = [][]rdstypes.DBSubnetGroup{{{DBSubnetGroupName: aws.String("db")}}}
		}
	}
	idx := f.groupPage
	f.groupPage++
	var items []rdstypes.DBSubnetGroup
	if idx < len(pages) {
		items = pages[idx]
	}
	return &awsrds.DescribeDBSubnetGroupsOutput{DBSubnetGroups: items, Marker: f.marker("DescribeDBSubnetGroups", idx, len(pages))}, nil
}

type denyClient struct{ calls int }

func (c *denyClient) Do(*http.Request) (*http.Response, error) {
	c.calls++
	return nil, errors.New("network call")
}

type scriptClient struct {
	fn func(*http.Request) (*http.Response, error)
}

func (c *scriptClient) Do(req *http.Request) (*http.Response, error) { return c.fn(req) }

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
	t.Setenv("AWS_ENDPOINT_URL", "https://127.0.0.1:9297")
}

func openSession(t *testing.T, settings awsread.Settings) *awsread.Session {
	t.Helper()
	sess, err := awsread.Open(context.Background(), settings)
	if err != nil {
		t.Fatalf("Open: unexpected error: %v", err)
	}
	return sess
}

func xmlResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Status: http.StatusText(http.StatusOK),
		Header: http.Header{"Content-Type": []string{"text/xml"}},
		Body:   io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}

func requestAction(req *http.Request) string {
	if req == nil || req.Body == nil {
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
	if action := values.Get("Action"); action != "" {
		return action
	}
	if req.URL != nil {
		return req.URL.Query().Get("Action")
	}
	return ""
}
