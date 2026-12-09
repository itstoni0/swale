package alb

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
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

const (
	testAccount = "111122223333"
	testRegion  = "us-east-1"

	arnWebLB   = "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/web/50dc6c495c0c9188"
	arnNLB     = "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/net/nlb/50dc6c495c0c9188"
	arnHTTPS   = "arn:aws:elasticloadbalancing:us-east-1:111122223333:listener/app/web/50dc6c495c0c9188/aaaaaaaaaaaaaaaa"
	arnHTTP    = "arn:aws:elasticloadbalancing:us-east-1:111122223333:listener/app/web/50dc6c495c0c9188/bbbbbbbbbbbbbbbb"
	arnOrphan  = "arn:aws:elasticloadbalancing:us-east-1:111122223333:listener/app/other/1111111111111111/cccccccccccccccc"
	arnMissing = "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/missing/1111111111111111"
	arnWebTG   = "arn:aws:elasticloadbalancing:us-east-1:111122223333:targetgroup/web/dddddddddddddddd"

	sslPolicy = "ELBSecurityPolicy-2016-08"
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
	webLinks := []inventory.Link{
		{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-1"},
		{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
		{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
	}
	listenerLinks := append([]inventory.Link{{
		Relation: network.RelationMemberOf, TargetType: TypeLoadBalancer, TargetID: "web",
	}}, webLinks...)
	want := []inventory.Resource{
		resource(TypeLoadBalancer, "api", "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/api", nil, map[string]string{
			"type": "application",
		}, nil),
		resource(TypeLoadBalancer, "web", arnWebLB, map[string]string{"Empty": "", "Name": "web"}, map[string]string{
			"access_logs_bucket":         "logs-bucket",
			"access_logs_enabled":        "true",
			"access_logs_prefix":         "web",
			"deletion_protection":        "true",
			"drop_invalid_header_fields": "false",
			"dns_name":                   "web-1.us-east-1.elb.amazonaws.com",
			"ip_address_type":            "ipv4",
			"scheme":                     "internet-facing",
			"security_group_1":           "sg-1",
			"security_group_2":           "sg-2",
			"security_group_count":       "2",
			"state":                      "active",
			"type":                       "application",
		}, webLinks),
		resource(TypeListener, arnOrphan, arnOrphan, nil, map[string]string{
			"load_balancer_arn": arnMissing,
			"port":              "80",
			"protocol":          "HTTP",
		}, nil),
		resource(TypeListener, arnHTTPS, arnHTTPS, map[string]string{"Name": "https"}, map[string]string{
			"load_balancer": "web", "load_balancer_arn": arnWebLB,
			"port":       "443",
			"protocol":   "HTTPS",
			"ssl_policy": sslPolicy,
		}, listenerLinks),
		resource(TypeListener, arnHTTP, arnHTTP, nil, map[string]string{
			"load_balancer": "web", "load_balancer_arn": arnWebLB,
		}, listenerLinks),
		resource(TypeTargetGroup, "hook", "arn:aws:elasticloadbalancing:us-east-1:111122223333:targetgroup/hook", nil, map[string]string{
			"target_type": "lambda",
		}, nil),
		resource(TypeTargetGroup, "web", arnWebTG, map[string]string{"Name": "web"}, map[string]string{
			"health_check_path":     "/health",
			"health_check_protocol": "HTTP",
			"port":                  "80",
			"protocol":              "HTTP",
			"target_type":           "ip",
		}, []inventory.Link{
			{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-1"},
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
	wantCalls := []string{
		"DescribeLoadBalancers", "DescribeLoadBalancers",
		"DescribeTags",
		"DescribeLoadBalancerAttributes",
		"DescribeListeners", "DescribeListeners",
		"DescribeTags",
		"DescribeTargetGroups", "DescribeTargetGroups",
		"DescribeTags",
	}
	if strings.Join(client.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
}

func TestCollectFailures(t *testing.T) {
	cases := []struct {
		name    string
		op      string
		mode    string
		failTag int
		nilTag  int
		text    string
	}{
		{name: "describe load balancers", op: "DescribeLoadBalancers", mode: "error", text: "describe load balancers"},
		{name: "describe listeners", op: "DescribeListeners", mode: "error", text: "describe listeners"},
		{name: "describe target groups", op: "DescribeTargetGroups", mode: "error", text: "describe target groups"},
		{name: "describe load balancer attributes", op: "DescribeLoadBalancerAttributes", mode: "error", text: "describe load balancer attributes"},
		{name: "nil load balancer attributes", op: "DescribeLoadBalancerAttributes", mode: "nil", text: "describe load balancer attributes returned no output"},
		{name: "nil load balancers", op: "DescribeLoadBalancers", mode: "nil", text: "describe load balancers returned no output"},
		{name: "nil listeners", op: "DescribeListeners", mode: "nil", text: "describe listeners returned no output"},
		{name: "nil target groups", op: "DescribeTargetGroups", mode: "nil", text: "describe target groups returned no output"},
		{name: "repeat load balancers", op: "DescribeLoadBalancers", mode: "repeat", text: "page token repeats"},
		{name: "repeat listeners", op: "DescribeListeners", mode: "repeat", text: "page token repeats"},
		{name: "repeat target groups", op: "DescribeTargetGroups", mode: "repeat", text: "page token repeats"},
		{name: "load balancer tags", mode: "tag", failTag: 1, text: "describe tags"},
		{name: "listener tags", mode: "tag", failTag: 2, text: "describe tags"},
		{name: "target group tags", mode: "tag", failTag: 3, text: "describe tags"},
		{name: "nil load balancer tags", mode: "tag", nilTag: 1, text: "describe tags returned no output"},
		{name: "nil listener tags", mode: "tag", nilTag: 2, text: "describe tags returned no output"},
		{name: "nil target group tags", mode: "tag", nilTag: 3, text: "describe tags returned no output"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeALB{failTag: tc.failTag, nilTag: tc.nilTag}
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
			if tc.failTag != 0 && !errors.Is(err, errAPI) {
				t.Fatalf("collect error %v does not wrap %v", err, errAPI)
			}
			if err == nil || !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("collect error %q, want %q", err, tc.text)
			}
			if got != nil {
				t.Fatalf("collect returned %#v on error", got)
			}
		})
	}
}

func TestCollectEmptyAccount(t *testing.T) {
	client := &fakeALB{empty: true}
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("resources %#v, want an empty list", got)
	}
	wantCalls := []string{"DescribeLoadBalancers", "DescribeTargetGroups"}
	if strings.Join(client.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls %v, want %v", client.calls, wantCalls)
	}
}

func TestCollectEmptyRegion(t *testing.T) {
	_, err := collect(context.Background(), &fakeALB{}, testAccount, " ")
	if !errors.Is(err, errEmptyRegion) {
		t.Fatalf("collect error %v does not wrap %v", err, errEmptyRegion)
	}
}

func TestDiscoverRejectsBadInput(t *testing.T) {
	_, err := Discover(context.Background(), nil)
	if !errors.Is(err, ErrNilSession) || !strings.HasPrefix(err.Error(), "discover load balancers:") {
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
	if err == nil || !strings.Contains(err.Error(), "discover load balancers:") || !strings.Contains(err.Error(), "get caller identity") {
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
	if err == nil || !strings.Contains(err.Error(), "describe load balancers") || got != nil {
		t.Fatalf("Discover error %v resources %#v", err, got)
	}
}

func TestNewAPIRefusesCreateLoadBalancer(t *testing.T) {
	setAWS(t)
	deny := &denyClient{}
	client := newAPI(openSession(t, awsread.Settings{HTTPClient: deny})).(*elasticloadbalancingv2.Client)
	_, err := client.CreateLoadBalancer(context.Background(), &elasticloadbalancingv2.CreateLoadBalancerInput{
		Name: aws.String("web"),
	})
	if !errors.Is(err, awsread.ErrNotReadOnly) {
		t.Fatalf("CreateLoadBalancer error %v", err)
	}
	if deny.calls != 0 {
		t.Fatalf("CreateLoadBalancer made %d network call(s)", deny.calls)
	}
	_, err = client.DescribeLoadBalancers(context.Background(), &elasticloadbalancingv2.DescribeLoadBalancersInput{})
	if errors.Is(err, awsread.ErrNotReadOnly) || deny.calls == 0 {
		t.Fatalf("DescribeLoadBalancers error %v calls %d", err, deny.calls)
	}
}

func happyClient() *fakeALB {
	return &fakeALB{
		lbPages: [][]elbv2types.LoadBalancer{
			{
				{
					LoadBalancerArn:   aws.String(arnWebLB),
					LoadBalancerName:  aws.String("web"),
					Type:              elbv2types.LoadBalancerTypeEnumApplication,
					DNSName:           aws.String("web-1.us-east-1.elb.amazonaws.com"),
					Scheme:            elbv2types.LoadBalancerSchemeEnumInternetFacing,
					IpAddressType:     elbv2types.IpAddressTypeIpv4,
					VpcId:             aws.String("vpc-1"),
					SecurityGroups:    []string{"sg-2", "", "sg-1", "sg-1"},
					State:             &elbv2types.LoadBalancerState{Code: elbv2types.LoadBalancerStateEnumActive},
					AvailabilityZones: []elbv2types.AvailabilityZone{{SubnetId: aws.String("subnet-b")}, {SubnetId: aws.String("")}, {SubnetId: aws.String("subnet-a")}, {SubnetId: aws.String(" subnet-a ")}},
				},
				{LoadBalancerArn: aws.String(arnWebLB), LoadBalancerName: aws.String("web"), Type: elbv2types.LoadBalancerTypeEnumApplication},
				{LoadBalancerArn: aws.String(""), LoadBalancerName: aws.String(" "), Type: elbv2types.LoadBalancerTypeEnumApplication},
				{LoadBalancerArn: aws.String(arnNLB), LoadBalancerName: aws.String("nlb"), Type: elbv2types.LoadBalancerTypeEnumNetwork, VpcId: aws.String("vpc-9")},
			},
			{
				{LoadBalancerName: aws.String("api"), Type: elbv2types.LoadBalancerTypeEnumApplication},
			},
		},
		listenerPages: map[string][][]elbv2types.Listener{
			arnWebLB: {
				{
					{ListenerArn: aws.String(arnHTTPS), LoadBalancerArn: aws.String(arnWebLB), Port: aws.Int32(443), Protocol: elbv2types.ProtocolEnumHttps, SslPolicy: aws.String(sslPolicy)},
					{Port: aws.Int32(9)},
					{ListenerArn: aws.String(arnHTTPS), LoadBalancerArn: aws.String(arnWebLB), Port: aws.Int32(443)},
					{ListenerArn: aws.String(arnHTTP), LoadBalancerArn: aws.String(arnWebLB)},
				},
				{
					{ListenerArn: aws.String(arnOrphan), LoadBalancerArn: aws.String(arnMissing), Port: aws.Int32(80), Protocol: elbv2types.ProtocolEnumHttp},
				},
			},
		},
		tgPages: [][]elbv2types.TargetGroup{
			{
				{
					TargetGroupArn:      aws.String(arnWebTG),
					TargetGroupName:     aws.String("web"),
					Protocol:            elbv2types.ProtocolEnumHttp,
					Port:                aws.Int32(80),
					TargetType:          elbv2types.TargetTypeEnumIp,
					VpcId:               aws.String("vpc-1"),
					HealthCheckProtocol: elbv2types.ProtocolEnumHttp,
					HealthCheckPath:     aws.String("/health"),
				},
				{TargetGroupArn: aws.String(arnWebTG), TargetGroupName: aws.String("web")},
				{TargetGroupName: aws.String(" ")},
			},
			{
				{TargetGroupName: aws.String("hook"), TargetType: elbv2types.TargetTypeEnumLambda},
			},
		},
		lbAttributes: map[string][]elbv2types.LoadBalancerAttribute{
			arnWebLB: {
				{Key: aws.String("access_logs.s3.enabled"), Value: aws.String("true")},
				{Key: aws.String("access_logs.s3.bucket"), Value: aws.String(" logs-bucket ")},
				{Key: aws.String("access_logs.s3.prefix"), Value: aws.String("web")},
				{Key: aws.String(" deletion_protection.enabled "), Value: aws.String("true")},
				{Key: aws.String("routing.http.drop_invalid_header_fields.enabled"), Value: aws.String("false")},
				{Key: aws.String("idle_timeout.timeout_seconds"), Value: aws.String("60")},
				{Key: aws.String("connection_logs.s3.bucket"), Value: aws.String("")},
				{Key: aws.String("waf.fail_open.enabled")},
			},
		},
		tags: map[string][]elbv2types.Tag{
			arnWebLB: {{Key: aws.String("")}, {Key: aws.String("Name"), Value: aws.String("web")}, {Key: aws.String("Empty")}},
			arnHTTPS: {{Key: aws.String("Name"), Value: aws.String("https")}},
			arnWebTG: {{Key: aws.String("Name"), Value: aws.String("web")}},
		},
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

func ids(resources []inventory.Resource) []string {
	out := make([]string, 0, len(resources))
	for _, res := range resources {
		out = append(out, res.Type+"/"+res.ID)
	}
	return out
}

type fakeALB struct {
	calls         []string
	errOp         string
	nilOp         string
	repeatOp      string
	empty         bool
	failTag       int
	nilTag        int
	tagCalls      int
	lbPages       [][]elbv2types.LoadBalancer
	lbPage        int
	listenerPages map[string][][]elbv2types.Listener
	listenerPage  map[string]int
	tgPages       [][]elbv2types.TargetGroup
	tgPage        int
	tags          map[string][]elbv2types.Tag
	lbAttributes  map[string][]elbv2types.LoadBalancerAttribute
	attributeARNs []string
}

func (f *fakeALB) gate(op string) error {
	f.calls = append(f.calls, op)
	if f.errOp == op {
		return errAPI
	}
	if f.nilOp == op {
		return errNil
	}
	return nil
}

func (f *fakeALB) marker(op string, idx, n int) *string {
	if f.repeatOp == op {
		return aws.String("again")
	}
	if idx+1 < n {
		return aws.String("page-2")
	}
	return nil
}

func (f *fakeALB) DescribeLoadBalancers(context.Context, *elasticloadbalancingv2.DescribeLoadBalancersInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeLoadBalancersOutput, error) {
	if err := f.gate("DescribeLoadBalancers"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	pages := f.lbPages
	if pages == nil {
		if f.empty {
			pages = [][]elbv2types.LoadBalancer{nil}
		} else {
			pages = [][]elbv2types.LoadBalancer{{defaultLB()}}
		}
	}
	idx := f.lbPage
	f.lbPage++
	var items []elbv2types.LoadBalancer
	if idx < len(pages) {
		items = pages[idx]
	}
	return &elasticloadbalancingv2.DescribeLoadBalancersOutput{LoadBalancers: items, NextMarker: f.marker("DescribeLoadBalancers", idx, len(pages))}, nil
}

func (f *fakeALB) DescribeListeners(_ context.Context, in *elasticloadbalancingv2.DescribeListenersInput, _ ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeListenersOutput, error) {
	if err := f.gate("DescribeListeners"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	key := ""
	if in != nil {
		key = aws.ToString(in.LoadBalancerArn)
	}
	var pages [][]elbv2types.Listener
	if f.listenerPages == nil {
		pages = [][]elbv2types.Listener{{defaultListener()}}
	} else if custom, ok := f.listenerPages[key]; ok {
		pages = custom
	} else {
		pages = [][]elbv2types.Listener{nil}
	}
	if f.listenerPage == nil {
		f.listenerPage = map[string]int{}
	}
	idx := f.listenerPage[key]
	f.listenerPage[key]++
	var items []elbv2types.Listener
	if idx < len(pages) {
		items = pages[idx]
	}
	return &elasticloadbalancingv2.DescribeListenersOutput{Listeners: items, NextMarker: f.marker("DescribeListeners", idx, len(pages))}, nil
}

func (f *fakeALB) DescribeTargetGroups(context.Context, *elasticloadbalancingv2.DescribeTargetGroupsInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeTargetGroupsOutput, error) {
	if err := f.gate("DescribeTargetGroups"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	pages := f.tgPages
	if pages == nil {
		if f.empty {
			pages = [][]elbv2types.TargetGroup{nil}
		} else {
			pages = [][]elbv2types.TargetGroup{{defaultTG()}}
		}
	}
	idx := f.tgPage
	f.tgPage++
	var items []elbv2types.TargetGroup
	if idx < len(pages) {
		items = pages[idx]
	}
	return &elasticloadbalancingv2.DescribeTargetGroupsOutput{TargetGroups: items, NextMarker: f.marker("DescribeTargetGroups", idx, len(pages))}, nil
}

func (f *fakeALB) DescribeLoadBalancerAttributes(_ context.Context, in *elasticloadbalancingv2.DescribeLoadBalancerAttributesInput, _ ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput, error) {
	if err := f.gate("DescribeLoadBalancerAttributes"); err != nil {
		if errors.Is(err, errNil) {
			return nil, nil
		}
		return nil, err
	}
	arn := aws.ToString(in.LoadBalancerArn)
	f.attributeARNs = append(f.attributeARNs, arn)
	return &elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput{Attributes: f.lbAttributes[arn]}, nil
}

func (f *fakeALB) DescribeTags(_ context.Context, in *elasticloadbalancingv2.DescribeTagsInput, _ ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeTagsOutput, error) {
	f.calls = append(f.calls, "DescribeTags")
	f.tagCalls++
	if f.failTag == f.tagCalls {
		return nil, errAPI
	}
	if f.nilTag == f.tagCalls {
		return nil, nil
	}
	descs := []elbv2types.TagDescription{{ResourceArn: aws.String(" ")}}
	if in != nil && f.tags != nil {
		for _, arn := range in.ResourceArns {
			if tags, ok := f.tags[arn]; ok {
				descs = append(descs, elbv2types.TagDescription{ResourceArn: aws.String(arn), Tags: tags})
			}
		}
	}
	return &elasticloadbalancingv2.DescribeTagsOutput{TagDescriptions: descs}, nil
}

func defaultLB() elbv2types.LoadBalancer {
	return elbv2types.LoadBalancer{
		LoadBalancerArn:  aws.String(arnWebLB),
		LoadBalancerName: aws.String("web"),
		Type:             elbv2types.LoadBalancerTypeEnumApplication,
		VpcId:            aws.String("vpc-1"),
	}
}

func defaultListener() elbv2types.Listener {
	return elbv2types.Listener{
		ListenerArn:     aws.String(arnHTTPS),
		LoadBalancerArn: aws.String(arnWebLB),
		Port:            aws.Int32(443),
		Protocol:        elbv2types.ProtocolEnumHttps,
	}
}

func defaultTG() elbv2types.TargetGroup {
	return elbv2types.TargetGroup{
		TargetGroupArn:  aws.String(arnWebTG),
		TargetGroupName: aws.String("web"),
		VpcId:           aws.String("vpc-1"),
	}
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

func TestListenerActionInventory(t *testing.T) {
	listener := elbv2types.Listener{ListenerArn: aws.String("listener"), Certificates: []elbv2types.Certificate{{CertificateArn: aws.String("cert")}}, DefaultActions: []elbv2types.Action{
		{Type: "redirect", RedirectConfig: &elbv2types.RedirectActionConfig{Protocol: aws.String("HTTPS"), StatusCode: "HTTP_301"}},
		{Type: "fixed-response", FixedResponseConfig: &elbv2types.FixedResponseActionConfig{ContentType: aws.String("text/plain"), StatusCode: aws.String("404")}},
		{Type: "forward", ForwardConfig: &elbv2types.ForwardActionConfig{TargetGroups: []elbv2types.TargetGroupTuple{{TargetGroupArn: aws.String("target"), Weight: aws.Int32(1)}}}},
	}}
	r, ok := listenerResource(listener, inventory.Resource{}, "", "", nil)
	if !ok || r.Attributes["certificate_arn"] != "cert" {
		t.Fatal(r)
	}
	for _, want := range []string{"HTTPS", "HTTP_301", "404", "target"} {
		if !strings.Contains(r.Attributes["default_actions"], want) {
			t.Fatal(want)
		}
	}
}

func TestDiscoverReadsLoadBalancerAttributesForEachBalancer(t *testing.T) {
	client := happyClient()
	if _, err := collect(context.Background(), client, testAccount, testRegion); err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	// The api load balancer has no ARN, so Discover does not read its attributes.
	// The network load balancer is not kept, so Discover does not read its attributes.
	if strings.Join(client.attributeARNs, ",") != arnWebLB {
		t.Fatalf("attribute calls %v, want %v", client.attributeARNs, []string{arnWebLB})
	}
}

func TestLoadBalancerWithoutAttributesKeepsOtherAttributes(t *testing.T) {
	client := &fakeALB{lbAttributes: map[string][]elbv2types.LoadBalancerAttribute{
		arnWebLB: {{Key: aws.String("deletion_protection.enabled"), Value: aws.String("false")}},
	}}
	got, err := collect(context.Background(), client, testAccount, testRegion)
	if err != nil {
		t.Fatalf("collect: unexpected error: %v", err)
	}
	lb := got[0]
	if lb.Type != TypeLoadBalancer || len(lb.Attributes) != 2 || lb.Attributes["type"] != "application" || lb.Attributes["deletion_protection"] != "false" {
		t.Fatalf("load balancer %#v", lb)
	}
	for _, key := range []string{"access_logs_enabled", "access_logs_bucket", "access_logs_prefix", "drop_invalid_header_fields"} {
		if _, ok := lb.Attributes[key]; ok {
			t.Fatalf("attribute %s is present without an API value", key)
		}
	}
}

func TestListenerDefaultActionKeys(t *testing.T) {
	listener := elbv2types.Listener{ListenerArn: aws.String("listener"), Protocol: elbv2types.ProtocolEnumHttp, DefaultActions: []elbv2types.Action{
		{Type: "redirect", RedirectConfig: &elbv2types.RedirectActionConfig{Protocol: aws.String(" HTTPS "), Port: aws.String("443"), StatusCode: "HTTP_301"}},
		{Type: "forward", TargetGroupArn: aws.String("target")},
		{Type: "redirect", RedirectConfig: &elbv2types.RedirectActionConfig{Host: aws.String("example.com")}},
	}}
	r, ok := listenerResource(listener, inventory.Resource{}, "", "", nil)
	if !ok {
		t.Fatal("listener is not kept")
	}
	want := map[string]string{
		"default_action_count":                  "3",
		"default_action_1_type":                 "redirect",
		"default_action_1_redirect_protocol":    "HTTPS",
		"default_action_1_redirect_port":        "443",
		"default_action_1_redirect_status_code": "HTTP_301",
		"default_action_2_type":                 "forward",
		"default_action_3_type":                 "redirect",
	}
	for key, value := range want {
		if r.Attributes[key] != value {
			t.Fatalf("attribute %s = %q, want %q\n%#v", key, r.Attributes[key], value, r.Attributes)
		}
	}
	for _, key := range []string{"default_action_2_redirect_protocol", "default_action_3_redirect_protocol", "default_action_3_redirect_port", "default_action_3_redirect_status_code"} {
		if _, ok := r.Attributes[key]; ok {
			t.Fatalf("attribute %s is present without an API value", key)
		}
	}
}

func TestListenerWithoutDefaultActionHasNoActionKeys(t *testing.T) {
	r, ok := listenerResource(elbv2types.Listener{ListenerArn: aws.String("listener")}, inventory.Resource{}, "", "", nil)
	if !ok {
		t.Fatal("listener is not kept")
	}
	for key := range r.Attributes {
		if strings.HasPrefix(key, "default_action") {
			t.Fatalf("attribute %s is present without a default action", key)
		}
	}
}
