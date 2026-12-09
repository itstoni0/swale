package ecs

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
	awsecs "github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	testAccount = "111122223333"
	testRegion  = "us-east-1"

	envName        = "DB_PASSWORD"
	envValue       = "env-value-swale-32-do-not-keep"
	plainEnvName   = "APP_ENV"
	plainEnvValue  = "plain-env-value-swale-32"
	secretName     = "API_TOKEN"
	otherSecret    = "DB_SECRET"
	secretARN      = "arn:aws:secretsmanager:us-east-1:111122223333:secret:swale-32-AbCdEf"
	otherSecretARN = "arn:aws:secretsmanager:us-east-1:111122223333:secret:other-32-GhIjKl"
	repoARN        = "arn:aws:secretsmanager:us-east-1:111122223333:secret:repo-32-ZyXwVu"
	namelessEnv    = "nameless-env-value-swale-32"
	namelessSecret = "arn:aws:secretsmanager:us-east-1:111122223333:secret:nameless-32-MnOpQr"

	arnWebCluster = "arn:aws:ecs:us-east-1:111122223333:cluster/web"
	arnOldCluster = "arn:aws:ecs:us-east-1:111122223333:cluster/old"
	arnNoName     = "arn:aws:ecs:us-east-1:111122223333:cluster/noname"
	arnAPICluster = "arn:aws:ecs:us-east-1:111122223333:cluster/api"

	arnServiceAPI    = "arn:aws:ecs:us-east-1:111122223333:service/web/api"
	arnServiceWorker = "arn:aws:ecs:us-east-1:111122223333:service/web/worker"
	arnServiceBlank  = "arn:aws:ecs:us-east-1:111122223333:service/web/blank"
	arnServiceOld    = "arn:aws:ecs:us-east-1:111122223333:service/web/old"
	arnServiceNoName = "arn:aws:ecs:us-east-1:111122223333:service/web/noname"

	arnTaskWeb    = "arn:aws:ecs:us-east-1:111122223333:task-definition/web:2"
	arnTaskJob    = "arn:aws:ecs:us-east-1:111122223333:task-definition/job:1"
	arnTaskOld    = "arn:aws:ecs:us-east-1:111122223333:task-definition/old:1"
	arnTaskNoName = "arn:aws:ecs:us-east-1:111122223333:task-definition/noname:1"

	targetGroupARN = "arn:aws:elasticloadbalancing:us-east-1:111122223333:targetgroup/web/50dc6c495c0c9188"
	taskRoleARN    = "arn:aws:iam::111122223333:role/web-task"
	execRoleARN    = "arn:aws:iam::111122223333:role/web-exec"
)

// webClusterConfiguration is the configuration JSON of the web cluster.
// A blank bucket name is left out.
const webClusterConfiguration = `{"execute_command_configuration":{"kms_key_id":"key-1",` +
	`"log_configuration":{"cloud_watch_encryption_enabled":true,"cloud_watch_log_group_name":"exec",` +
	`"s3_bucket_encryption_enabled":false,"s3_key_prefix":"exec/"},"logging":"OVERRIDE"},` +
	`"managed_storage_configuration":{"kms_key_id":"key-2"}}`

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
		resource(TypeCluster, "api", arnAPICluster, nil, map[string]string{
			"active_services_count":              "0",
			"configuration":                      "{}",
			"default_capacity_provider_strategy": "[]",
			"pending_tasks_count":                "0",
			"running_tasks_count":                "0",
		}, nil),
		resource(TypeCluster, "web", arnWebCluster, map[string]string{
			"Empty": "",
			"Name":  "web",
		}, map[string]string{
			"active_services_count":   "2",
			"capacity_provider_1":     "FARGATE",
			"capacity_provider_2":     "FARGATE_SPOT",
			"capacity_provider_count": "2",
			"configuration":           webClusterConfiguration,
			"container_insights":      "enhanced",
			"pending_tasks_count":     "1",
			"running_tasks_count":     "3",
			"status":                  "ACTIVE",
			"default_capacity_provider_strategy": `[{"capacity_provider":"FARGATE","weight":1,"base":2},` +
				`{"capacity_provider":"FARGATE_SPOT","weight":4,"base":0}]`,
		}, nil),
		resource(TypeService, "web/api", arnServiceAPI, map[string]string{"Name": "api"}, map[string]string{
			"assign_public_ip":                   "ENABLED",
			"cluster":                            "web",
			"desired_count":                      "2",
			"enable_ecs_managed_tags":            "true",
			"deployment_minimum_healthy_percent": "50",
			"deployment_maximum_percent":         "150",
			"launch_type":                        "FARGATE",
			"running_count":                      "1",
			"security_group_1":                   "sg-1",
			"security_group_2":                   "sg-2",
			"security_group_count":               "2",
			"status":                             "ACTIVE",
			"load_balancer_bindings":             fmt.Sprintf(`{"%s":{"container_name":"web","container_port":80,"target_group_arn":"%s"}}`, targetGroupARN, targetGroupARN),
			"target_group_1":                     targetGroupARN,
			"target_group_count":                 "1",
			"task_definition":                    arnTaskWeb,
		}, []inventory.Link{
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
		}),
		resource(TypeService, "web/blank", arnServiceBlank, nil, map[string]string{
			"cluster":                            "web",
			"desired_count":                      "1",
			"enable_ecs_managed_tags":            "false",
			"running_count":                      "0",
			"status":                             "ACTIVE",
			"deployment_minimum_healthy_percent": "0",
		}, nil),
		resource(TypeService, "web/worker", "arn:aws:ecs:us-east-1:111122223333:service/web/worker", nil, map[string]string{
			"cluster":                 "web",
			"desired_count":           "0",
			"enable_ecs_managed_tags": "false",
			"running_count":           "0",
			"status":                  "ACTIVE",
		}, nil),
		resource(TypeTaskDefinition, "job:1", "arn:aws:ecs:us-east-1:111122223333:task-definition/job:1", nil, map[string]string{
			"family":   "job",
			"revision": "1",
		}, nil),
		resource(TypeTaskDefinition, "web:2", arnTaskWeb, map[string]string{"Name": "web"}, webTaskAttributes(), nil),
	}
	if len(got) != len(want) {
		t.Fatalf("got %d resources, want %d\n%#v", len(got), len(want), ids(got))
	}
	for i := range want {
		if !sameResource(got[i], want[i]) {
			t.Fatalf("resource %d\ngot:  %#v\nwant: %#v", i, got[i], want[i])
		}
	}
	text := inventoryJSON(t, got)
	for _, secret := range []string{envValue, plainEnvValue, secretARN, otherSecretARN, repoARN, namelessEnv, namelessSecret} {
		if strings.Contains(text, secret) {
			t.Fatalf("inventory JSON contains %q", secret)
		}
	}
	wantCalls := []string{
		"ListClusters", "ListClusters",
		"DescribeClusters",
		"ListServices",
		"ListServices", "ListServices",
		"DescribeServices",
		"ListTaskDefinitions", "ListTaskDefinitions",
		"DescribeTaskDefinition", "DescribeTaskDefinition", "DescribeTaskDefinition", "DescribeTaskDefinition",
	}
	if strings.Join(client.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
	wantInclude := fmt.Sprint([][]ecstypes.ClusterField{{
		ecstypes.ClusterFieldTags, ecstypes.ClusterFieldSettings, ecstypes.ClusterFieldConfigurations,
	}})
	if fmt.Sprint(client.include) != wantInclude {
		t.Fatalf("describe clusters include %v, want %v", client.include, wantInclude)
	}
}

// TestClusterConfigurationJSON checks the configuration shapes that the happy client does not cover.
func TestClusterConfigurationJSON(t *testing.T) {
	tests := []struct {
		name string
		in   *ecstypes.ClusterConfiguration
		want string
	}{
		{name: "nil", want: "{}"},
		{name: "empty", in: &ecstypes.ClusterConfiguration{}, want: "{}"},
		{
			name: "execute command with no log configuration",
			in: &ecstypes.ClusterConfiguration{ExecuteCommandConfiguration: &ecstypes.ExecuteCommandConfiguration{
				Logging: ecstypes.ExecuteCommandLoggingDefault,
			}},
			want: `{"execute_command_configuration":{"logging":"DEFAULT"}}`,
		},
		{
			name: "fargate storage key",
			in: &ecstypes.ClusterConfiguration{ManagedStorageConfiguration: &ecstypes.ManagedStorageConfiguration{
				FargateEphemeralStorageKmsKeyId: aws.String("key-3"),
			}},
			want: `{"managed_storage_configuration":{"fargate_ephemeral_storage_kms_key_id":"key-3"}}`,
		},
		{
			name: "bucket encryption",
			in: &ecstypes.ClusterConfiguration{ExecuteCommandConfiguration: &ecstypes.ExecuteCommandConfiguration{
				LogConfiguration: &ecstypes.ExecuteCommandLogConfiguration{S3EncryptionEnabled: true, S3BucketName: aws.String("logs")},
			}},
			want: `{"execute_command_configuration":{"log_configuration":{"cloud_watch_encryption_enabled":false,` +
				`"s3_bucket_encryption_enabled":true,"s3_bucket_name":"logs"}}}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := configurationJSON(test.in); got != test.want {
				t.Fatalf("configuration JSON = %s, want %s", got, test.want)
			}
		})
	}
}

func TestEnvironmentValuesStayOutOfInventoryJSON(t *testing.T) {
	client := &fakeECS{
		taskPages: [][]string{{arnTaskWeb}},
		tasks: map[string]taskResult{
			arnTaskWeb: {def: webTaskDefinition()},
		},
		empty: false,
	}
	// No clusters. The task definition still holds the secret values.
	client.clusterPages = [][]string{nil}
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	text := inventoryJSON(t, got)
	for _, secret := range []string{envValue, plainEnvValue, secretARN, otherSecretARN, repoARN, namelessEnv, namelessSecret} {
		if strings.Contains(text, secret) {
			t.Fatalf("inventory JSON contains %q\n%s", secret, text)
		}
	}
	if !strings.Contains(text, envName) || !strings.Contains(text, plainEnvName) || !strings.Contains(text, secretName) || !strings.Contains(text, otherSecret) {
		t.Fatalf("inventory JSON does not contain the variable names\n%s", text)
	}
	if !strings.Contains(text, inventory.Redacted) {
		t.Fatalf("inventory JSON does not contain the redaction marker\n%s", text)
	}
	task := resourceByID(t, got, "web:2")
	if task.Attributes["container_1_env_1_name"] != plainEnvName || task.Attributes["container_1_env_1_value"] != inventory.Redacted {
		t.Fatalf("env attributes %#v", task.Attributes)
	}
	if task.Attributes["container_1_env_2_name"] != envName || task.Attributes["container_1_env_2_value"] != inventory.Redacted {
		t.Fatalf("env attributes %#v", task.Attributes)
	}
	if task.Attributes["container_1_secret_1_value_from"] != inventory.Redacted || task.Attributes["container_1_secret_2_value_from"] != inventory.Redacted {
		t.Fatalf("secret attributes %#v", task.Attributes)
	}
	if task.Attributes["container_1_repository_credentials"] != inventory.Redacted {
		t.Fatalf("repository credentials %#v", task.Attributes)
	}
}

func TestCollectFailures(t *testing.T) {
	cases := []struct {
		name string
		op   string
		mode string
		text string
	}{
		{name: "list clusters", op: "ListClusters", mode: "error", text: "list clusters"},
		{name: "describe clusters", op: "DescribeClusters", mode: "error", text: "describe clusters"},
		{name: "list services", op: "ListServices", mode: "error", text: "list services"},
		{name: "describe services", op: "DescribeServices", mode: "error", text: "describe services"},
		{name: "list task definitions", op: "ListTaskDefinitions", mode: "error", text: "list task definitions"},
		{name: "describe task definition", op: "DescribeTaskDefinition", mode: "error", text: "describe task definition"},
		{name: "nil list clusters", op: "ListClusters", mode: "nil", text: "list clusters returned no output"},
		{name: "nil describe clusters", op: "DescribeClusters", mode: "nil", text: "describe clusters returned no output"},
		{name: "nil list services", op: "ListServices", mode: "nil", text: "list services returned no output"},
		{name: "nil describe services", op: "DescribeServices", mode: "nil", text: "describe services returned no output"},
		{name: "nil list task definitions", op: "ListTaskDefinitions", mode: "nil", text: "list task definitions returned no output"},
		{name: "nil describe task definition", op: "DescribeTaskDefinition", mode: "nil", text: "describe task definition returned no output"},
		{name: "repeat list clusters", op: "ListClusters", mode: "repeat", text: "page token repeats"},
		{name: "repeat list services", op: "ListServices", mode: "repeat", text: "page token repeats"},
		{name: "repeat list task definitions", op: "ListTaskDefinitions", mode: "repeat", text: "page token repeats"},
		{name: "empty task definition", op: "DescribeTaskDefinition", mode: "empty-task", text: "returned no task definition"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeECS{}
			switch tc.mode {
			case "error":
				client.errOp = tc.op
			case "nil":
				client.nilOp = tc.op
			case "repeat":
				client.repeatOp = tc.op
			case "empty-task":
				client.emptyTask = true
			}
			got, err := collect(context.Background(), client, testAccount, testRegion)
			if !errors.Is(err, errAPI) && tc.mode == "error" {
				t.Fatalf("collect error %v does not wrap %v", err, errAPI)
			}
			if err == nil {
				t.Fatal("collect returned no error")
			}
			if !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("collect error %q does not contain %q", err, tc.text)
			}
			if got != nil {
				t.Fatalf("collect returned %#v on error", got)
			}
		})
	}
}

func TestCollectEmptyAccount(t *testing.T) {
	client := &fakeECS{empty: true}
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("resources %#v, want an empty list", got)
	}
	wantCalls := []string{"ListClusters", "ListTaskDefinitions"}
	if strings.Join(client.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
}

func TestCollectEmptyRegion(t *testing.T) {
	_, err := collect(context.Background(), &fakeECS{}, testAccount, " ")
	if !errors.Is(err, errEmptyRegion) {
		t.Fatalf("collect error %v does not wrap %v", err, errEmptyRegion)
	}
}

func TestDiscoverRejectsBadInput(t *testing.T) {
	_, err := Discover(context.Background(), nil)
	if !errors.Is(err, ErrNilSession) {
		t.Fatalf("Discover error %v does not wrap %v", err, ErrNilSession)
	}
	if !strings.HasPrefix(err.Error(), "discover ecs:") {
		t.Fatalf("Discover error %q", err)
	}
	_, err = Discover(nil, &awsread.Session{})
	if !errors.Is(err, ErrNilContext) {
		t.Fatalf("Discover error %v does not wrap %v", err, ErrNilContext)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Discover(canceled, &awsread.Session{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Discover error %v does not wrap %v", err, context.Canceled)
	}
}

func TestDiscoverReturnsCallerError(t *testing.T) {
	setAWS(t)
	sess := openSession(t, awsread.Settings{HTTPClient: &denyClient{}})
	_, err := Discover(context.Background(), sess)
	if err == nil {
		t.Fatal("Discover returned no error")
	}
	if !strings.Contains(err.Error(), "discover ecs:") || !strings.Contains(err.Error(), "get caller identity") {
		t.Fatalf("Discover error %q", err)
	}
}

func TestDiscoverReturnsListErrorFromTheSession(t *testing.T) {
	setAWS(t)
	script := &scriptClient{fn: func(req *http.Request) (*http.Response, error) {
		if requestAction(req) == "GetCallerIdentity" {
			body := "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>" + testAccount + "</Account><Arn>arn:aws:iam::" + testAccount + ":user/discovery</Arn><UserId>AIDATEST</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"
			return xmlResponse(body), nil
		}
		return nil, errAPI
	}}
	sess := openSession(t, awsread.Settings{HTTPClient: script})
	got, err := Discover(context.Background(), sess)
	if err == nil {
		t.Fatal("Discover returned no error")
	}
	if !strings.Contains(err.Error(), "list clusters") {
		t.Fatalf("Discover error %q does not name list clusters", err)
	}
	if got != nil {
		t.Fatalf("Discover returned %#v on error", got)
	}
}

func TestNewAPIRefusesCreateCluster(t *testing.T) {
	setAWS(t)
	deny := &denyClient{}
	sess := openSession(t, awsread.Settings{HTTPClient: deny})
	client := newAPI(sess).(*awsecs.Client)
	_, err := client.CreateCluster(context.Background(), &awsecs.CreateClusterInput{
		ClusterName: aws.String("web"),
	})
	if !errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("CreateCluster error %v does not wrap %v", err, awsread.ErrNotReadOnly)
	}
	if deny.calls != 0 {
		t.Fatalf("CreateCluster made %d network call(s)", deny.calls)
	}
	before := deny.calls
	_, err = client.ListClusters(context.Background(), &awsecs.ListClustersInput{})
	if errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatal("ListClusters was refused")
	}
	if deny.calls == before {
		t.Fatal("ListClusters made no network call")
	}
}

func happyClient() *fakeECS {
	return &fakeECS{
		clusterPages: [][]string{
			{arnWebCluster, "", arnWebCluster, arnOldCluster, arnNoName},
			{arnAPICluster},
		},
		clusters: map[string]ecstypes.Cluster{
			arnWebCluster: {
				ClusterArn:          aws.String(arnWebCluster),
				ClusterName:         aws.String("web"),
				Status:              aws.String("ACTIVE"),
				ActiveServicesCount: 2,
				RunningTasksCount:   3,
				PendingTasksCount:   1,
				CapacityProviders:   []string{"FARGATE_SPOT", "", "FARGATE", "FARGATE"},
				DefaultCapacityProviderStrategy: []ecstypes.CapacityProviderStrategyItem{
					{CapacityProvider: aws.String("FARGATE_SPOT"), Weight: 4},
					{CapacityProvider: aws.String(" ")},
					{CapacityProvider: aws.String("FARGATE"), Weight: 1, Base: 2},
				},
				Settings: []ecstypes.ClusterSetting{
					{Name: "other", Value: aws.String("on")},
					{Name: ecstypes.ClusterSettingNameContainerInsights, Value: aws.String(" ")},
					{Name: ecstypes.ClusterSettingNameContainerInsights, Value: aws.String("enhanced")},
				},
				Configuration: &ecstypes.ClusterConfiguration{
					ExecuteCommandConfiguration: &ecstypes.ExecuteCommandConfiguration{
						KmsKeyId: aws.String("key-1"),
						Logging:  ecstypes.ExecuteCommandLoggingOverride,
						LogConfiguration: &ecstypes.ExecuteCommandLogConfiguration{
							CloudWatchEncryptionEnabled: true,
							CloudWatchLogGroupName:      aws.String("exec"),
							S3BucketName:                aws.String(" "),
							S3KeyPrefix:                 aws.String("exec/"),
						},
					},
					ManagedStorageConfiguration: &ecstypes.ManagedStorageConfiguration{
						KmsKeyId: aws.String("key-2"),
					},
				},
				Tags: []ecstypes.Tag{
					{Key: aws.String(""), Value: aws.String("skip")},
					{Key: nil, Value: aws.String("skip")},
					{Key: aws.String("Name"), Value: aws.String("web")},
					{Key: aws.String("Empty"), Value: nil},
				},
			},
			arnOldCluster: {
				ClusterArn:  aws.String(arnOldCluster),
				ClusterName: aws.String("old"),
				Status:      aws.String("INACTIVE"),
			},
			arnNoName: {
				ClusterArn: aws.String(arnNoName),
				Status:     aws.String("ACTIVE"),
			},
			arnAPICluster: {
				ClusterName: aws.String("api"),
			},
		},
		servicePages: map[string][][]string{
			arnWebCluster: {
				{arnServiceAPI, "", arnServiceAPI, arnServiceOld, arnServiceNoName},
				{arnServiceWorker, arnServiceBlank},
			},
		},
		services: map[string]ecstypes.Service{
			arnServiceAPI: {
				ServiceArn:           aws.String(arnServiceAPI),
				ServiceName:          aws.String("api"),
				Status:               aws.String("ACTIVE"),
				LaunchType:           ecstypes.LaunchTypeFargate,
				DesiredCount:         2,
				RunningCount:         1,
				TaskDefinition:       aws.String(arnTaskWeb),
				EnableECSManagedTags: true,
				DeploymentConfiguration: &ecstypes.DeploymentConfiguration{
					MinimumHealthyPercent: aws.Int32(50),
					MaximumPercent:        aws.Int32(150),
				},
				NetworkConfiguration: &ecstypes.NetworkConfiguration{
					AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
						Subnets:        []string{"subnet-b", "", "subnet-a", " subnet-a "},
						SecurityGroups: []string{"sg-2", "", "sg-1", "sg-1"},
						AssignPublicIp: ecstypes.AssignPublicIpEnabled,
					},
				},
				LoadBalancers: []ecstypes.LoadBalancer{
					{TargetGroupArn: aws.String(targetGroupARN), ContainerName: aws.String("web"), ContainerPort: aws.Int32(80)},
					{TargetGroupArn: aws.String(" ")},
				},
				Tags: []ecstypes.Tag{{Key: aws.String("Name"), Value: aws.String("api")}},
			},
			arnServiceWorker: {
				ServiceName:  aws.String("worker"),
				Status:       aws.String("ACTIVE"),
				DesiredCount: 0,
				RunningCount: 0,
			},
			arnServiceBlank: {
				ServiceArn:   aws.String(arnServiceBlank),
				ServiceName:  aws.String("blank"),
				Status:       aws.String("ACTIVE"),
				DesiredCount: 1,
				DeploymentConfiguration: &ecstypes.DeploymentConfiguration{
					MinimumHealthyPercent: aws.Int32(0),
				},
				NetworkConfiguration: &ecstypes.NetworkConfiguration{
					AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
						Subnets:        []string{"", " "},
						SecurityGroups: []string{" "},
					},
				},
				LoadBalancers: []ecstypes.LoadBalancer{{TargetGroupArn: aws.String("")}},
			},
			arnServiceOld: {
				ServiceArn:  aws.String(arnServiceOld),
				ServiceName: aws.String("old"),
				Status:      aws.String("INACTIVE"),
			},
			arnServiceNoName: {
				ServiceArn: aws.String(arnServiceNoName),
				Status:     aws.String("ACTIVE"),
			},
		},
		taskPages: [][]string{
			{arnTaskWeb, "", arnTaskWeb, arnTaskOld, arnTaskNoName},
			{arnTaskJob},
		},
		tasks: map[string]taskResult{
			arnTaskWeb: {
				def:  webTaskDefinition(),
				tags: []ecstypes.Tag{{Key: aws.String("Name"), Value: aws.String("web")}, {Key: aws.String("")}},
			},
			arnTaskJob: {
				def: &ecstypes.TaskDefinition{
					Family:   aws.String("job"),
					Revision: 1,
				},
			},
			arnTaskOld: {
				def: &ecstypes.TaskDefinition{
					Family:            aws.String("old"),
					Revision:          1,
					Status:            ecstypes.TaskDefinitionStatusInactive,
					TaskDefinitionArn: aws.String(arnTaskOld),
				},
			},
			arnTaskNoName: {
				def: &ecstypes.TaskDefinition{
					Revision:          4,
					TaskDefinitionArn: aws.String(arnTaskNoName),
				},
			},
		},
	}
}

func webTaskDefinition() *ecstypes.TaskDefinition {
	return &ecstypes.TaskDefinition{
		Family:            aws.String("web"),
		Revision:          2,
		Status:            ecstypes.TaskDefinitionStatusActive,
		TaskDefinitionArn: aws.String(arnTaskWeb),
		NetworkMode:       ecstypes.NetworkModeAwsvpc,
		Cpu:               aws.String("256"),
		Memory:            aws.String("512"),
		ExecutionRoleArn:  aws.String(execRoleARN),
		TaskRoleArn:       aws.String(taskRoleARN),
		RequiresCompatibilities: []ecstypes.Compatibility{
			ecstypes.CompatibilityFargate,
			"",
			ecstypes.CompatibilityEc2,
		},
		ContainerDefinitions: []ecstypes.ContainerDefinition{
			{
				Image: aws.String("skip"),
				Environment: []ecstypes.KeyValuePair{
					{Name: aws.String(""), Value: aws.String(namelessEnv)},
				},
				Secrets: []ecstypes.Secret{
					{Name: aws.String(" "), ValueFrom: aws.String(namelessSecret)},
				},
			},
			{
				Cpu: 1, Memory: aws.Int32(32), MemoryReservation: aws.Int32(8),
				Name:                   aws.String("app"),
				Image:                  aws.String("public.ecr.aws/docker/library/nginx:stable"),
				Essential:              aws.Bool(true),
				Privileged:             aws.Bool(true),
				ReadonlyRootFilesystem: aws.Bool(false),
				PortMappings: []ecstypes.PortMapping{
					{},
					{ContainerPort: aws.Int32(8080), HostPort: aws.Int32(8080)},
					{ContainerPort: aws.Int32(80), Protocol: ecstypes.TransportProtocolTcp},
				},
				Environment: []ecstypes.KeyValuePair{
					{Name: aws.String(envName), Value: aws.String(envValue)},
					{Name: aws.String(" "), Value: aws.String(namelessEnv)},
					{Name: aws.String(plainEnvName), Value: aws.String(plainEnvValue)},
				},
				Secrets: []ecstypes.Secret{
					{Name: aws.String(" "), ValueFrom: aws.String(namelessSecret)},
					{Name: aws.String(otherSecret), ValueFrom: aws.String(otherSecretARN)},
					{Name: aws.String(secretName), ValueFrom: aws.String(secretARN)},
				},
				RepositoryCredentials: &ecstypes.RepositoryCredentials{
					CredentialsParameter: aws.String(repoARN),
				},
			},
			{
				Name:                   aws.String("logger"),
				Essential:              aws.Bool(false),
				Privileged:             aws.Bool(false),
				ReadonlyRootFilesystem: aws.Bool(true),
			},
			{
				Name:  aws.String(" sidecar "),
				Image: aws.String("public.ecr.aws/docker/library/busybox:stable"),
				RepositoryCredentials: &ecstypes.RepositoryCredentials{
					CredentialsParameter: aws.String(" "),
				},
			},
		},
	}
}

func webTaskAttributes() map[string]string {
	return map[string]string{
		"compatibility_1":                      "EC2",
		"compatibility_2":                      "FARGATE",
		"compatibility_count":                  "2",
		"container_1_env_1_name":               plainEnvName,
		"container_1_env_1_value":              inventory.Redacted,
		"container_1_env_2_name":               envName,
		"container_1_env_2_value":              inventory.Redacted,
		"container_1_env_count":                "2",
		"container_1_essential":                "true",
		"container_1_image":                    "public.ecr.aws/docker/library/nginx:stable",
		"container_1_name":                     "app",
		"container_1_port_1":                   "80/tcp",
		"container_1_port_2":                   "8080",
		"container_1_port_count":               "2",
		"container_1_privileged":               "true",
		"container_1_readonly_root_filesystem": "false",
		"container_1_repository_credentials":   inventory.Redacted,
		"container_1_secret_1_name":            secretName,
		"container_1_secret_1_value_from":      inventory.Redacted,
		"container_1_secret_2_name":            otherSecret,
		"container_1_secret_2_value_from":      inventory.Redacted,
		"container_1_secret_count":             "2",
		"container_2_essential":                "false",
		"container_2_name":                     "logger",
		"container_2_privileged":               "false",
		"container_2_readonly_root_filesystem": "true",
		"container_3_image":                    "public.ecr.aws/docker/library/busybox:stable",
		"container_3_name":                     "sidecar",
		"container_3_privileged":               "false",
		"container_count":                      "3",
		"container_definitions":                `[{"cpu":1,"essential":true,"image":"public.ecr.aws/docker/library/nginx:stable","memory":32,"memoryReservation":8,"name":"app","portMappings":[{"containerPort":8080,"hostPort":8080},{"containerPort":80,"protocol":"tcp"}],"privileged":true,"readonlyRootFilesystem":false},{"essential":false,"name":"logger","privileged":false,"readonlyRootFilesystem":true},{"image":"public.ecr.aws/docker/library/busybox:stable","name":"sidecar"}]`,
		"cpu":                                  "256",
		"execution_role_arn":                   execRoleARN,
		"family":                               "web",
		"memory":                               "512",
		"network_mode":                         "awsvpc",
		"revision":                             "2",
		"status":                               "ACTIVE",
		"task_role_arn":                        taskRoleARN,
	}
}

func resource(resType, id, arn string, tags, attrs map[string]string, links []inventory.Link) inventory.Resource {
	return inventory.Resource{
		Type:       resType,
		ID:         id,
		ARN:        arn,
		Account:    testAccount,
		Region:     testRegion,
		Managed:    inventory.StatusUnknown,
		Tags:       tags,
		Attributes: attrs,
		Links:      links,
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
	t.Fatalf("resource %s is missing in %v", id, ids(resources))
	return inventory.Resource{}
}

func ids(resources []inventory.Resource) []string {
	out := make([]string, 0, len(resources))
	for _, res := range resources {
		out = append(out, res.Type+"/"+res.ID)
	}
	return out
}

type taskResult struct {
	def  *ecstypes.TaskDefinition
	tags []ecstypes.Tag
}

type fakeECS struct {
	calls     []string
	include   [][]ecstypes.ClusterField
	errOp     string
	nilOp     string
	repeatOp  string
	emptyTask bool
	empty     bool

	clusterPages [][]string
	clusters     map[string]ecstypes.Cluster
	clusterPage  int

	servicePages map[string][][]string
	services     map[string]ecstypes.Service
	servicePage  map[string]int

	taskPages [][]string
	tasks     map[string]taskResult
	taskPage  int
}

func (f *fakeECS) gate(op string) error {
	f.calls = append(f.calls, op)
	if f.errOp == op {
		return errAPI
	}
	if f.nilOp == op {
		return errNil
	}
	return nil
}

func (f *fakeECS) token(op string, idx, n int) *string {
	if f.repeatOp == op {
		return aws.String("again")
	}
	if idx+1 < n {
		return aws.String("page-2")
	}
	return nil
}

func (f *fakeECS) stringPages(custom [][]string, fallback string) [][]string {
	if custom != nil {
		return custom
	}
	if f.empty {
		return [][]string{nil}
	}
	return [][]string{{fallback}}
}

func (f *fakeECS) ListClusters(_ context.Context, _ *awsecs.ListClustersInput, _ ...func(*awsecs.Options)) (*awsecs.ListClustersOutput, error) {
	if err := f.gate("ListClusters"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	pages := f.stringPages(f.clusterPages, arnWebCluster)
	idx := f.clusterPage
	f.clusterPage++
	var items []string
	if idx < len(pages) {
		items = pages[idx]
	}
	return &awsecs.ListClustersOutput{ClusterArns: items, NextToken: f.token("ListClusters", idx, len(pages))}, nil
}

func (f *fakeECS) DescribeClusters(_ context.Context, in *awsecs.DescribeClustersInput, _ ...func(*awsecs.Options)) (*awsecs.DescribeClustersOutput, error) {
	if in != nil {
		f.include = append(f.include, in.Include)
	}
	if err := f.gate("DescribeClusters"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	if f.clusters == nil {
		item := ecstypes.Cluster{
			ClusterArn:  aws.String(arnWebCluster),
			ClusterName: aws.String("web"),
			Status:      aws.String("ACTIVE"),
		}
		return &awsecs.DescribeClustersOutput{Clusters: []ecstypes.Cluster{item}}, nil
	}
	var items []ecstypes.Cluster
	if in != nil {
		for _, arn := range in.Clusters {
			if item, ok := f.clusters[arn]; ok {
				items = append(items, item)
			}
		}
	}
	return &awsecs.DescribeClustersOutput{Clusters: items}, nil
}

func (f *fakeECS) ListServices(_ context.Context, in *awsecs.ListServicesInput, _ ...func(*awsecs.Options)) (*awsecs.ListServicesOutput, error) {
	if err := f.gate("ListServices"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	key := ""
	if in != nil {
		key = aws.ToString(in.Cluster)
	}
	var pages [][]string
	if f.servicePages == nil {
		pages = f.stringPages(nil, arnServiceAPI)
	} else if custom, ok := f.servicePages[key]; ok {
		pages = custom
	} else {
		pages = [][]string{nil}
	}
	if f.servicePage == nil {
		f.servicePage = map[string]int{}
	}
	idx := f.servicePage[key]
	f.servicePage[key]++
	var items []string
	if idx < len(pages) {
		items = pages[idx]
	}
	return &awsecs.ListServicesOutput{ServiceArns: items, NextToken: f.token("ListServices", idx, len(pages))}, nil
}

func (f *fakeECS) DescribeServices(_ context.Context, in *awsecs.DescribeServicesInput, _ ...func(*awsecs.Options)) (*awsecs.DescribeServicesOutput, error) {
	if err := f.gate("DescribeServices"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	if f.services == nil {
		item := ecstypes.Service{
			ServiceArn:  aws.String(arnServiceAPI),
			ServiceName: aws.String("api"),
			Status:      aws.String("ACTIVE"),
		}
		return &awsecs.DescribeServicesOutput{Services: []ecstypes.Service{item}}, nil
	}
	var items []ecstypes.Service
	if in != nil {
		for _, arn := range in.Services {
			if item, ok := f.services[arn]; ok {
				items = append(items, item)
			}
		}
	}
	return &awsecs.DescribeServicesOutput{Services: items}, nil
}

func (f *fakeECS) ListTaskDefinitions(_ context.Context, _ *awsecs.ListTaskDefinitionsInput, _ ...func(*awsecs.Options)) (*awsecs.ListTaskDefinitionsOutput, error) {
	if err := f.gate("ListTaskDefinitions"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	pages := f.stringPages(f.taskPages, arnTaskWeb)
	idx := f.taskPage
	f.taskPage++
	var items []string
	if idx < len(pages) {
		items = pages[idx]
	}
	return &awsecs.ListTaskDefinitionsOutput{TaskDefinitionArns: items, NextToken: f.token("ListTaskDefinitions", idx, len(pages))}, nil
}

func (f *fakeECS) DescribeTaskDefinition(_ context.Context, in *awsecs.DescribeTaskDefinitionInput, _ ...func(*awsecs.Options)) (*awsecs.DescribeTaskDefinitionOutput, error) {
	if err := f.gate("DescribeTaskDefinition"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	if f.emptyTask {
		return &awsecs.DescribeTaskDefinitionOutput{}, nil
	}
	arn := ""
	if in != nil {
		arn = aws.ToString(in.TaskDefinition)
	}
	if f.tasks == nil {
		def := ecstypes.TaskDefinition{
			Family:            aws.String("web"),
			Revision:          1,
			Status:            ecstypes.TaskDefinitionStatusActive,
			TaskDefinitionArn: aws.String(arnTaskWeb),
		}
		return &awsecs.DescribeTaskDefinitionOutput{TaskDefinition: &def}, nil
	}
	item, ok := f.tasks[arn]
	if !ok || item.def == nil {
		return &awsecs.DescribeTaskDefinitionOutput{}, nil
	}
	return &awsecs.DescribeTaskDefinitionOutput{TaskDefinition: item.def, Tags: item.tags}, nil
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
		StatusCode:    http.StatusOK,
		Status:        http.StatusText(http.StatusOK),
		Header:        http.Header{"Content-Type": []string{"text/xml"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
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
