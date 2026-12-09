//go:build emulator

package iam

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	awsiam "github.com/aws/aws-sdk-go-v2/service/iam"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	emulatorAccount = "000000000000"
	roleApp         = "swale-app"
	roleBatch       = "swale-batch"
	roleLinked      = "swale-linked"
	policyName      = "swale-app-policy"
	inlineApp       = "swale-app-inline"
	inlineBatch     = "swale-batch-inline"
)

func TestEmulatorDiscoversRoles(t *testing.T) {
	requireEmulatorEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	raw := awsiam.NewFromConfig(loadConfig(t))
	trustAppDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	trustBatchDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ecs-tasks.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	trustLinkedDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"s3.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	attachedDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:ListBucket","Resource":"arn:aws:s3:::swale-bucket-a"}]}`
	inlineAppDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:GetEncryptionConfiguration","Resource":"*"}]}`
	inlineBatchDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:GetBucketVersioning","Resource":"*"}]}`

	deleteRole(ctx, raw, roleApp, policyName, inlineApp)
	deleteRole(ctx, raw, roleBatch, "", inlineBatch)
	deleteLinkedRole(ctx, raw, roleLinked)
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		deleteRole(cleanCtx, raw, roleApp, policyName, inlineApp)
		deleteRole(cleanCtx, raw, roleBatch, "", inlineBatch)
		deleteLinkedRole(cleanCtx, raw, roleLinked)
	})

	appARN := createRole(t, ctx, raw, roleApp, "/", trustAppDoc)
	batchARN := createRole(t, ctx, raw, roleBatch, "/", trustBatchDoc)
	linkedARN := createRole(t, ctx, raw, roleLinked, "/aws-service-role/s3.amazonaws.com/", trustLinkedDoc)
	policyARN := createPolicy(t, ctx, raw, policyName, attachedDoc)
	if _, err := raw.AttachRolePolicy(ctx, &awsiam.AttachRolePolicyInput{
		RoleName:  aws.String(roleApp),
		PolicyArn: aws.String(policyARN),
	}); err != nil {
		t.Fatalf("attach policy: %v", err)
	}
	if _, err := raw.PutRolePolicy(ctx, &awsiam.PutRolePolicyInput{
		RoleName:       aws.String(roleApp),
		PolicyName:     aws.String(inlineApp),
		PolicyDocument: aws.String(inlineAppDoc),
	}); err != nil {
		t.Fatalf("put inline app: %v", err)
	}
	if _, err := raw.PutRolePolicy(ctx, &awsiam.PutRolePolicyInput{
		RoleName:       aws.String(roleBatch),
		PolicyName:     aws.String(inlineBatch),
		PolicyDocument: aws.String(inlineBatchDoc),
	}); err != nil {
		t.Fatalf("put inline batch: %v", err)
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
	for _, role := range got.Resources {
		found[role.ID] = role
		if serviceLinked(attr(role, "path")) && attr(role, "out_of_scope") != "true" {
			t.Fatalf("service-linked role %s is in scope", role.ID)
		}
	}
	app, ok := found[roleApp]
	if !ok {
		t.Fatalf("discovery did not find %s", roleApp)
	}
	batch, ok := found[roleBatch]
	if !ok {
		t.Fatalf("discovery did not find %s", roleBatch)
	}
	linked, ok := found[roleLinked]
	if !ok {
		t.Fatalf("discovery did not find %s", roleLinked)
	}
	assertRoleIdentity(t, app, appARN)
	assertRoleIdentity(t, batch, batchARN)
	assertRoleIdentity(t, linked, linkedARN)
	if attr(app, "out_of_scope") != "false" || attr(batch, "out_of_scope") != "false" || attr(linked, "out_of_scope") != "true" {
		t.Fatalf("scope app %s batch %s linked %s", attr(app, "out_of_scope"), attr(batch, "out_of_scope"), attr(linked, "out_of_scope"))
	}
	if !jsonEqual(attr(app, "trust_policy"), trustAppDoc) {
		t.Fatalf("app trust %s", attr(app, "trust_policy"))
	}
	if !jsonEqual(attr(batch, "trust_policy"), trustBatchDoc) {
		t.Fatalf("batch trust %s", attr(batch, "trust_policy"))
	}
	if attr(app, "attached_policy_count") != "1" || attr(app, "attached_policy_1_name") != policyName || attr(app, "attached_policy_1_arn") != policyARN || !jsonEqual(attr(app, "attached_policy_1_document"), attachedDoc) {
		t.Fatalf("app attached %#v", app.Attributes)
	}
	if attr(app, "inline_policy_count") != "1" || attr(app, "inline_policy_1_name") != inlineApp || !jsonEqual(attr(app, "inline_policy_1_document"), inlineAppDoc) {
		t.Fatalf("app inline %#v", app.Attributes)
	}
	if attr(batch, "attached_policy_count") != "0" {
		t.Fatalf("batch attached %#v", batch.Attributes)
	}
	if attr(batch, "inline_policy_count") != "1" || attr(batch, "inline_policy_1_name") != inlineBatch || !jsonEqual(attr(batch, "inline_policy_1_document"), inlineBatchDoc) {
		t.Fatalf("batch inline %#v", batch.Attributes)
	}
	if attr(linked, "attached_policy_count") != "" || attr(linked, "inline_policy_count") != "" {
		t.Fatalf("service-linked policies %#v", linked.Attributes)
	}
}

func assertRoleIdentity(t *testing.T, role inventory.Resource, arn string) {
	t.Helper()
	if role.Type != TypeRole || role.Managed != inventory.StatusUnknown {
		t.Fatalf("type %q managed %q", role.Type, role.Managed)
	}
	if role.ARN != arn {
		t.Fatalf("ARN %q, want %q", role.ARN, arn)
	}
	if role.Account != emulatorAccount {
		t.Fatalf("account %q", role.Account)
	}
	// IAM is global, so a role has no Region.
	if role.Region != "" {
		t.Fatalf("region %q", role.Region)
	}
}

func createRole(t *testing.T, ctx context.Context, client *awsiam.Client, name, path, trust string) string {
	t.Helper()
	out, err := client.CreateRole(ctx, &awsiam.CreateRoleInput{
		RoleName:                 aws.String(name),
		Path:                     aws.String(path),
		AssumeRolePolicyDocument: aws.String(trust),
	})
	if err != nil {
		t.Fatalf("create role %s: %v", name, err)
	}
	if out.Role == nil || out.Role.Arn == nil || *out.Role.Arn == "" {
		t.Fatalf("create role %s returned no ARN", name)
	}
	return *out.Role.Arn
}

func createPolicy(t *testing.T, ctx context.Context, client *awsiam.Client, name, doc string) string {
	t.Helper()
	out, err := client.CreatePolicy(ctx, &awsiam.CreatePolicyInput{
		PolicyName:     aws.String(name),
		PolicyDocument: aws.String(doc),
	})
	if err != nil {
		t.Fatalf("create policy %s: %v", name, err)
	}
	if out.Policy == nil || out.Policy.Arn == nil || *out.Policy.Arn == "" {
		t.Fatalf("create policy %s returned no ARN", name)
	}
	return *out.Policy.Arn
}

func deleteRole(ctx context.Context, client *awsiam.Client, roleName, managedPolicy, inlinePolicy string) {
	if inlinePolicy != "" {
		_, _ = client.DeleteRolePolicy(ctx, &awsiam.DeleteRolePolicyInput{
			RoleName:   aws.String(roleName),
			PolicyName: aws.String(inlinePolicy),
		})
	}
	if managedPolicy != "" {
		arn := "arn:aws:iam::" + emulatorAccount + ":policy/" + managedPolicy
		_, _ = client.DetachRolePolicy(ctx, &awsiam.DetachRolePolicyInput{
			RoleName:  aws.String(roleName),
			PolicyArn: aws.String(arn),
		})
		_, _ = client.DeletePolicy(ctx, &awsiam.DeletePolicyInput{PolicyArn: aws.String(arn)})
	}
	_, _ = client.DeleteRole(ctx, &awsiam.DeleteRoleInput{RoleName: aws.String(roleName)})
}

func deleteLinkedRole(ctx context.Context, client *awsiam.Client, roleName string) {
	_, _ = client.DeleteServiceLinkedRole(ctx, &awsiam.DeleteServiceLinkedRoleInput{RoleName: aws.String(roleName)})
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
