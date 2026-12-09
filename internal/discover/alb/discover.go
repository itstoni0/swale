// Package alb discovers application load balancers, listeners, and target groups.
// The package calls Elastic Load Balancing through an awsread session.
// The read-only check on that session refuses a write.
// Discover reads one account and one Region.
// Discover returns inventory resources.
// Discover does not store the resources.
// Discover keeps an application load balancer.
// Discover skips a network load balancer and a gateway load balancer.
package alb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why Discover refused the call.
var (
	ErrNilSession  = errors.New("session is nil")
	ErrNilContext  = errors.New("context is nil")
	errEmptyRegion = errors.New("region is empty")
)

// These type names are the inventory resource types for an application load balancer.
const (
	TypeLoadBalancer = "aws_lb"
	TypeListener     = "aws_lb_listener"
	TypeTargetGroup  = "aws_lb_target_group"
)

const tagLimit = 20

// api is the load balancer read API that Discover calls.
type api interface {
	DescribeLoadBalancers(context.Context, *elasticloadbalancingv2.DescribeLoadBalancersInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeLoadBalancersOutput, error)
	DescribeListeners(context.Context, *elasticloadbalancingv2.DescribeListenersInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeListenersOutput, error)
	DescribeTargetGroups(context.Context, *elasticloadbalancingv2.DescribeTargetGroupsInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeTargetGroupsOutput, error)
	DescribeTags(context.Context, *elasticloadbalancingv2.DescribeTagsInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeTagsOutput, error)
	DescribeLoadBalancerAttributes(context.Context, *elasticloadbalancingv2.DescribeLoadBalancerAttributesInput, ...func(*elasticloadbalancingv2.Options)) (*elasticloadbalancingv2.DescribeLoadBalancerAttributesOutput, error)
}

// loadBalancerAttributeKeys maps a load balancer attribute key from the API to an inventory attribute key.
// Discover keeps only these keys.
// Discover does not keep an attribute that has an empty value.
var loadBalancerAttributeKeys = map[string]string{
	"access_logs.s3.enabled":                          "access_logs_enabled",
	"access_logs.s3.bucket":                           "access_logs_bucket",
	"access_logs.s3.prefix":                           "access_logs_prefix",
	"deletion_protection.enabled":                     "deletion_protection",
	"routing.http.drop_invalid_header_fields.enabled": "drop_invalid_header_fields",
}

// Compile-time check: the SDK client implements api.
var _ api = (*elasticloadbalancingv2.Client)(nil)

// Discover reads application load balancers, listeners, and target groups.
// Discover reads every API page.
// The result order is load balancer, listener, then target group.
// Each group is sorted by ID.
// A load balancer links to its VPC and to each subnet.
// A listener links to its load balancer, and to the same VPC and subnets.
// A target group links to its VPC.
// Discover reads the attributes of each load balancer that has an ARN.
// The attributes are access logs, deletion protection, and the invalid header drop.
// A listener stores each default action type in order.
// A redirect action also stores its protocol, its port, and its status code.
// The VPC link relation is member_of.
// The subnet link relation is uses.
// The VPC ID and the subnet ID are the IDs that network discovery emits.
// The managed status is unknown.
// Discover makes no write call.
func Discover(ctx context.Context, sess *awsread.Session) ([]inventory.Resource, error) {
	if err := validate(ctx, sess); err != nil {
		return nil, err
	}
	caller, err := sess.Caller(ctx)
	if err != nil {
		return nil, fmt.Errorf("discover load balancers: %w", err)
	}
	return collect(ctx, newAPI(sess), caller.AccountID, caller.Region)
}

// newAPI builds the load balancer client from the read-only session.
func newAPI(sess *awsread.Session) api {
	return elasticloadbalancingv2.NewFromConfig(sess.Config())
}

func validate(ctx context.Context, sess *awsread.Session) error {
	if sess == nil {
		return fmt.Errorf("discover load balancers: %w", ErrNilSession)
	}
	if ctx == nil {
		return fmt.Errorf("discover load balancers: %w", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("discover load balancers: %w", err)
	}
	return nil
}

func collect(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	region = strings.TrimSpace(region)
	if region == "" {
		return nil, fmt.Errorf("discover load balancers: %w", errEmptyRegion)
	}
	balancers, byARN, err := readLoadBalancers(ctx, client, account, region)
	if err != nil {
		return nil, err
	}
	listeners, err := readListeners(ctx, client, account, region, balancers, byARN)
	if err != nil {
		return nil, err
	}
	groups, err := readTargetGroups(ctx, client, account, region)
	if err != nil {
		return nil, err
	}
	resources := make([]inventory.Resource, 0, len(balancers)+len(listeners)+len(groups))
	resources = append(resources, balancers...)
	resources = append(resources, listeners...)
	resources = append(resources, groups...)
	return resources, nil
}

func readLoadBalancers(ctx context.Context, client api, account, region string) ([]inventory.Resource, map[string]inventory.Resource, error) {
	raw, err := listLoadBalancers(ctx, client)
	if err != nil {
		return nil, nil, err
	}
	var resources []inventory.Resource
	byARN := map[string]inventory.Resource{}
	var tagARNs []string
	for _, item := range raw {
		res, apiARN, ok := loadBalancerResource(item, account, region)
		if !ok {
			continue
		}
		resources = append(resources, res)
		if apiARN == "" {
			continue
		}
		byARN[apiARN] = res
		tagARNs = append(tagARNs, apiARN)
	}
	tags, err := readTags(ctx, client, tagARNs)
	if err != nil {
		return nil, nil, err
	}
	sortByID(resources)
	for i := range resources {
		resources[i].Tags = tagsFor(tags, tagARN(resources[i], byARN))
		if _, ok := byARN[resources[i].ARN]; !ok {
			continue
		}
		attrs, err := readLoadBalancerAttributes(ctx, client, resources[i].ARN)
		if err != nil {
			return nil, nil, err
		}
		for key, value := range attrs {
			resources[i].Attributes = addString(resources[i].Attributes, key, value)
		}
		byARN[resources[i].ARN] = resources[i]
	}
	return resources, byARN, nil
}

// readLoadBalancerAttributes reads the attributes of one load balancer.
// The result holds only the keys in loadBalancerAttributeKeys.
func readLoadBalancerAttributes(ctx context.Context, client api, arn string) (map[string]string, error) {
	out, err := client.DescribeLoadBalancerAttributes(ctx, &elasticloadbalancingv2.DescribeLoadBalancerAttributesInput{LoadBalancerArn: aws.String(arn)})
	if err != nil {
		return nil, fmt.Errorf("discover load balancers: describe load balancer attributes: %w", err)
	}
	if out == nil {
		return nil, errors.New("discover load balancers: describe load balancer attributes returned no output")
	}
	var attrs map[string]string
	for _, item := range out.Attributes {
		key, ok := loadBalancerAttributeKeys[strings.TrimSpace(aws.ToString(item.Key))]
		if !ok {
			continue
		}
		attrs = addString(attrs, key, strings.TrimSpace(aws.ToString(item.Value)))
	}
	return attrs, nil
}

func tagARN(res inventory.Resource, byARN map[string]inventory.Resource) string {
	if _, ok := byARN[res.ARN]; ok {
		return res.ARN
	}
	return ""
}

func listLoadBalancers(ctx context.Context, client api) ([]elbv2types.LoadBalancer, error) {
	var items []elbv2types.LoadBalancer
	seenToken := map[string]struct{}{}
	seenARN := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.DescribeLoadBalancers(ctx, &elasticloadbalancingv2.DescribeLoadBalancersInput{Marker: marker})
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe load balancers: %w", err)
		}
		if out == nil {
			return nil, errors.New("discover load balancers: describe load balancers returned no output")
		}
		for _, item := range out.LoadBalancers {
			arn := strings.TrimSpace(aws.ToString(item.LoadBalancerArn))
			if arn != "" {
				if _, ok := seenARN[arn]; ok {
					continue
				}
				seenARN[arn] = struct{}{}
			}
			items = append(items, item)
		}
		next, more, err := nextToken(seenToken, out.NextMarker)
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe load balancers: %w", err)
		}
		if !more {
			return items, nil
		}
		marker = aws.String(next)
	}
}

func loadBalancerResource(item elbv2types.LoadBalancer, account, region string) (inventory.Resource, string, bool) {
	if item.Type != elbv2types.LoadBalancerTypeEnumApplication {
		return inventory.Resource{}, "", false
	}
	name := strings.TrimSpace(aws.ToString(item.LoadBalancerName))
	if name == "" {
		return inventory.Resource{}, "", false
	}
	apiARN := strings.TrimSpace(aws.ToString(item.LoadBalancerArn))
	res := baseResource(TypeLoadBalancer, name, elbARN(apiARN, region, account, "loadbalancer/app/"+name), account, region)
	var attrs map[string]string
	attrs = addString(attrs, "dns_name", strings.TrimSpace(aws.ToString(item.DNSName)))
	attrs = addString(attrs, "scheme", strings.TrimSpace(string(item.Scheme)))
	attrs = addString(attrs, "state", stateCode(item.State))
	attrs = addString(attrs, "ip_address_type", strings.TrimSpace(string(item.IpAddressType)))
	attrs = addString(attrs, "type", string(item.Type))
	attrs = addList(attrs, "security_group", item.SecurityGroups)
	res.Attributes = attrs
	res.Links = loadBalancerLinks(item)
	return res, apiARN, true
}

func stateCode(state *elbv2types.LoadBalancerState) string {
	if state == nil {
		return ""
	}
	return strings.TrimSpace(string(state.Code))
}

func loadBalancerLinks(item elbv2types.LoadBalancer) []inventory.Link {
	var links []inventory.Link
	links = appendLink(links, network.RelationMemberOf, network.TypeVPC, strings.TrimSpace(aws.ToString(item.VpcId)))
	for _, subnet := range subnetIDs(item.AvailabilityZones) {
		links = appendLink(links, network.RelationUses, network.TypeSubnet, subnet)
	}
	if len(links) == 0 {
		return nil
	}
	return links
}

func subnetIDs(zones []elbv2types.AvailabilityZone) []string {
	var ids []string
	for _, zone := range zones {
		ids = append(ids, aws.ToString(zone.SubnetId))
	}
	return cleanList(ids)
}

func readListeners(ctx context.Context, client api, account, region string, balancers []inventory.Resource, byARN map[string]inventory.Resource) ([]inventory.Resource, error) {
	var raw []elbv2types.Listener
	for _, lb := range balancers {
		if _, ok := byARN[lb.ARN]; !ok {
			continue
		}
		found, err := listListeners(ctx, client, lb.ARN)
		if err != nil {
			return nil, err
		}
		raw = append(raw, found...)
	}
	var tagARNs []string
	for _, item := range raw {
		arn := strings.TrimSpace(aws.ToString(item.ListenerArn))
		if arn == "" {
			continue
		}
		tagARNs = append(tagARNs, arn)
	}
	tags, err := readTags(ctx, client, tagARNs)
	if err != nil {
		return nil, err
	}
	var resources []inventory.Resource
	for _, item := range raw {
		parentARN := strings.TrimSpace(aws.ToString(item.LoadBalancerArn))
		res, ok := listenerResource(item, byARN[parentARN], account, region, tags)
		if !ok {
			continue
		}
		resources = append(resources, res)
	}
	sortByID(resources)
	return resources, nil
}

func listListeners(ctx context.Context, client api, loadBalancerARN string) ([]elbv2types.Listener, error) {
	var items []elbv2types.Listener
	seenToken := map[string]struct{}{}
	seenARN := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.DescribeListeners(ctx, &elasticloadbalancingv2.DescribeListenersInput{
			LoadBalancerArn: aws.String(loadBalancerARN),
			Marker:          marker,
		})
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe listeners: %w", err)
		}
		if out == nil {
			return nil, errors.New("discover load balancers: describe listeners returned no output")
		}
		for _, item := range out.Listeners {
			arn := strings.TrimSpace(aws.ToString(item.ListenerArn))
			if arn != "" {
				if _, ok := seenARN[arn]; ok {
					continue
				}
				seenARN[arn] = struct{}{}
			}
			items = append(items, item)
		}
		next, more, err := nextToken(seenToken, out.NextMarker)
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe listeners: %w", err)
		}
		if !more {
			return items, nil
		}
		marker = aws.String(next)
	}
}

// ListenerAction holds the read-only settings used in the generated default action.
type ListenerAction struct {
	Type            string
	Order           *int32
	Target          string
	Redirect, Fixed map[string]string
	Groups          []ListenerTarget
}
type ListenerTarget struct {
	ARN    string
	Weight *int32
}

func listenerResource(item elbv2types.Listener, parent inventory.Resource, account, region string, tags map[string]map[string]string) (inventory.Resource, bool) {
	arn := strings.TrimSpace(aws.ToString(item.ListenerArn))
	if arn == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeListener, arn, arn, account, region)
	res.Tags = tagsFor(tags, arn)
	var attrs map[string]string
	attrs = addInt32(attrs, "port", item.Port)
	attrs = addString(attrs, "protocol", strings.TrimSpace(string(item.Protocol)))
	attrs = addString(attrs, "ssl_policy", strings.TrimSpace(aws.ToString(item.SslPolicy)))
	attrs = addString(attrs, "load_balancer_arn", aws.ToString(item.LoadBalancerArn))
	if len(item.Certificates) > 0 {
		attrs = addString(attrs, "certificate_arn", aws.ToString(item.Certificates[0].CertificateArn))
	}
	var actions []ListenerAction
	for _, action := range item.DefaultActions {
		value := ListenerAction{Type: string(action.Type), Order: action.Order, Target: aws.ToString(action.TargetGroupArn)}
		if cfg := action.RedirectConfig; cfg != nil {
			value.Redirect = map[string]string{"status_code": string(cfg.StatusCode)}
			for k, v := range map[string]*string{"host": cfg.Host, "path": cfg.Path, "port": cfg.Port, "protocol": cfg.Protocol, "query": cfg.Query} {
				if v != nil {
					value.Redirect[k] = *v
				}
			}
		}
		if cfg := action.FixedResponseConfig; cfg != nil {
			value.Fixed = map[string]string{"content_type": aws.ToString(cfg.ContentType)}
			if cfg.StatusCode != nil {
				value.Fixed["status_code"] = *cfg.StatusCode
			}
		}
		if cfg := action.ForwardConfig; cfg != nil && value.Target == "" {
			for _, t := range cfg.TargetGroups {
				value.Groups = append(value.Groups, ListenerTarget{aws.ToString(t.TargetGroupArn), t.Weight})
			}
		}
		actions = append(actions, value)
	}
	if len(actions) > 0 {
		data, _ := json.Marshal(actions)
		attrs = addString(attrs, "default_actions", string(data))
	}
	attrs = addDefaultActions(attrs, item.DefaultActions)
	if parent.ID != "" {
		attrs = addString(attrs, "load_balancer", parent.ID)
		links := appendLink(nil, network.RelationMemberOf, TypeLoadBalancer, parent.ID)
		links = append(links, parent.Links...)
		res.Links = links
	}
	res.Attributes = attrs
	return res, true
}

// addDefaultActions stores flat keys for each listener default action.
// The keys keep the API order.
// The keys are default_action_count, default_action_N_type, and the redirect keys.
// The redirect keys are default_action_N_redirect_protocol, default_action_N_redirect_port, and default_action_N_redirect_status_code.
func addDefaultActions(attrs map[string]string, actions []elbv2types.Action) map[string]string {
	if len(actions) == 0 {
		return attrs
	}
	attrs = addString(attrs, "default_action_count", strconv.Itoa(len(actions)))
	for i, action := range actions {
		prefix := "default_action_" + strconv.Itoa(i+1)
		attrs = addString(attrs, prefix+"_type", strings.TrimSpace(string(action.Type)))
		if cfg := action.RedirectConfig; cfg != nil {
			attrs = addString(attrs, prefix+"_redirect_protocol", strings.TrimSpace(aws.ToString(cfg.Protocol)))
			attrs = addString(attrs, prefix+"_redirect_port", strings.TrimSpace(aws.ToString(cfg.Port)))
			attrs = addString(attrs, prefix+"_redirect_status_code", strings.TrimSpace(string(cfg.StatusCode)))
		}
	}
	return attrs
}

func readTargetGroups(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	raw, err := listTargetGroups(ctx, client)
	if err != nil {
		return nil, err
	}
	var tagARNs []string
	for _, item := range raw {
		name := strings.TrimSpace(aws.ToString(item.TargetGroupName))
		arn := strings.TrimSpace(aws.ToString(item.TargetGroupArn))
		if name == "" || arn == "" {
			continue
		}
		tagARNs = append(tagARNs, arn)
	}
	tags, err := readTags(ctx, client, tagARNs)
	if err != nil {
		return nil, err
	}
	var resources []inventory.Resource
	for _, item := range raw {
		res, ok := targetGroupResource(item, account, region, tags)
		if !ok {
			continue
		}
		resources = append(resources, res)
	}
	sortByID(resources)
	return resources, nil
}

func listTargetGroups(ctx context.Context, client api) ([]elbv2types.TargetGroup, error) {
	var items []elbv2types.TargetGroup
	seenToken := map[string]struct{}{}
	seenARN := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.DescribeTargetGroups(ctx, &elasticloadbalancingv2.DescribeTargetGroupsInput{Marker: marker})
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe target groups: %w", err)
		}
		if out == nil {
			return nil, errors.New("discover load balancers: describe target groups returned no output")
		}
		for _, item := range out.TargetGroups {
			arn := strings.TrimSpace(aws.ToString(item.TargetGroupArn))
			if arn != "" {
				if _, ok := seenARN[arn]; ok {
					continue
				}
				seenARN[arn] = struct{}{}
			}
			items = append(items, item)
		}
		next, more, err := nextToken(seenToken, out.NextMarker)
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe target groups: %w", err)
		}
		if !more {
			return items, nil
		}
		marker = aws.String(next)
	}
}

func targetGroupResource(item elbv2types.TargetGroup, account, region string, tags map[string]map[string]string) (inventory.Resource, bool) {
	name := strings.TrimSpace(aws.ToString(item.TargetGroupName))
	if name == "" {
		return inventory.Resource{}, false
	}
	apiARN := strings.TrimSpace(aws.ToString(item.TargetGroupArn))
	res := baseResource(TypeTargetGroup, name, elbARN(apiARN, region, account, "targetgroup/"+name), account, region)
	res.Tags = tagsFor(tags, apiARN)
	var attrs map[string]string
	attrs = addString(attrs, "protocol", strings.TrimSpace(string(item.Protocol)))
	attrs = addInt32(attrs, "port", item.Port)
	attrs = addString(attrs, "target_type", strings.TrimSpace(string(item.TargetType)))
	attrs = addString(attrs, "health_check_protocol", strings.TrimSpace(string(item.HealthCheckProtocol)))
	attrs = addString(attrs, "health_check_path", strings.TrimSpace(aws.ToString(item.HealthCheckPath)))
	res.Attributes = attrs
	vpc := strings.TrimSpace(aws.ToString(item.VpcId))
	if vpc != "" {
		res.Links = appendLink(nil, network.RelationMemberOf, network.TypeVPC, vpc)
	}
	return res, true
}

func readTags(ctx context.Context, client api, arns []string) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	arns = cleanList(arns)
	if len(arns) == 0 {
		return out, nil
	}
	for _, chunk := range chunks(arns, tagLimit) {
		page, err := client.DescribeTags(ctx, &elasticloadbalancingv2.DescribeTagsInput{ResourceArns: chunk})
		if err != nil {
			return nil, fmt.Errorf("discover load balancers: describe tags: %w", err)
		}
		if page == nil {
			return nil, errors.New("discover load balancers: describe tags returned no output")
		}
		for _, item := range page.TagDescriptions {
			arn := strings.TrimSpace(aws.ToString(item.ResourceArn))
			if arn == "" {
				continue
			}
			out[arn] = tagMap(item.Tags)
		}
	}
	return out, nil
}

func tagsFor(all map[string]map[string]string, arn string) map[string]string {
	if strings.TrimSpace(arn) == "" {
		return nil
	}
	tags := all[arn]
	if len(tags) == 0 {
		return nil
	}
	return tags
}

func baseResource(resType, id, arn, account, region string) inventory.Resource {
	return inventory.Resource{
		Type:    resType,
		ID:      id,
		ARN:     arn,
		Account: account,
		Region:  region,
		Managed: inventory.StatusUnknown,
	}
}

func elbARN(apiARN, region, account, suffix string) string {
	if apiARN != "" {
		return apiARN
	}
	return "arn:aws:elasticloadbalancing:" + region + ":" + account + ":" + suffix
}

func sortByID(resources []inventory.Resource) {
	slices.SortFunc(resources, func(a, b inventory.Resource) int {
		return strings.Compare(a.ID, b.ID)
	})
}

func chunks(ids []string, size int) [][]string {
	var out [][]string
	for start := 0; start < len(ids); start += size {
		end := start + size
		if end > len(ids) {
			end = len(ids)
		}
		out = append(out, ids[start:end])
	}
	return out
}

func nextToken(seen map[string]struct{}, token *string) (string, bool, error) {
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

func cleanList(values []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	slices.Sort(out)
	return out
}

func addList(attrs map[string]string, prefix string, values []string) map[string]string {
	items := cleanList(values)
	if len(items) == 0 {
		return attrs
	}
	attrs = addString(attrs, prefix+"_count", strconv.Itoa(len(items)))
	for i, item := range items {
		attrs = addString(attrs, prefix+"_"+strconv.Itoa(i+1), item)
	}
	return attrs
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

func addInt32(attrs map[string]string, key string, value *int32) map[string]string {
	if value == nil {
		return attrs
	}
	return addString(attrs, key, strconv.FormatInt(int64(*value), 10))
}

func tagMap(tags []elbv2types.Tag) map[string]string {
	var out map[string]string
	for _, tag := range tags {
		key := strings.TrimSpace(aws.ToString(tag.Key))
		if key == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[key] = aws.ToString(tag.Value)
	}
	return out
}

func appendLink(links []inventory.Link, relation, targetType, targetID string) []inventory.Link {
	if targetID == "" {
		return links
	}
	return append(links, inventory.Link{
		Relation:   relation,
		TargetType: targetType,
		TargetID:   targetID,
	})
}
