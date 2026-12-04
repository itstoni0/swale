// Package iam discovers IAM roles in one AWS account.
// The package calls IAM through an awsread session.
// Discover reads the trust policy, each attached policy, and each inline policy.
// Discover stores each policy document as text.
// Discover returns inventory values.
// Discover does not store the resources.
// Discover marks a service-linked role as out of scope.
// Discover does not read the attached policies of a service-linked role.
// Discover does not read the inline policies of a service-linked role.
package iam

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsiam "github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
)

// These errors tell why Discover refused the call.
var (
	ErrNilSession  = errors.New("session is nil")
	ErrNilContext  = errors.New("context is nil")
	errEmptyRegion = errors.New("region is empty")
)

const (
	// TypeRole is the inventory type for an IAM role.
	TypeRole            = "aws_iam_role"
	serviceLinkedPrefix = "/aws-service-role/"
)

// api is the set of read calls for one role discovery.
type api interface {
	ListRoles(context.Context, *awsiam.ListRolesInput, ...func(*awsiam.Options)) (*awsiam.ListRolesOutput, error)
	GetRole(context.Context, *awsiam.GetRoleInput, ...func(*awsiam.Options)) (*awsiam.GetRoleOutput, error)
	ListAttachedRolePolicies(context.Context, *awsiam.ListAttachedRolePoliciesInput, ...func(*awsiam.Options)) (*awsiam.ListAttachedRolePoliciesOutput, error)
	GetPolicy(context.Context, *awsiam.GetPolicyInput, ...func(*awsiam.Options)) (*awsiam.GetPolicyOutput, error)
	GetPolicyVersion(context.Context, *awsiam.GetPolicyVersionInput, ...func(*awsiam.Options)) (*awsiam.GetPolicyVersionOutput, error)
	ListRolePolicies(context.Context, *awsiam.ListRolePoliciesInput, ...func(*awsiam.Options)) (*awsiam.ListRolePoliciesOutput, error)
	GetRolePolicy(context.Context, *awsiam.GetRolePolicyInput, ...func(*awsiam.Options)) (*awsiam.GetRolePolicyOutput, error)
}

// Compile-time check: the SDK client implements api.
var _ api = (*awsiam.Client)(nil)

// role is one IAM role before conversion.
// The public result is an inventory resource.
type role struct {
	id          string
	arn         string
	account     string
	region      string
	path        string
	outOfScope  bool
	trustPolicy string
	attached    []attachedPolicy
	inline      []inlinePolicy
}

// attachedPolicy is one managed policy on a role.
// Document is the default policy version.
type attachedPolicy struct {
	Name     string
	ARN      string
	Document string
}

// inlinePolicy is one inline policy on a role.
// Document is the policy document.
type inlinePolicy struct {
	Name     string
	Document string
}

// Discover returns the IAM roles in the account.
// Each role is an inventory resource.
// Region on each role is the session Region.
// IAM is a global service. The Region records the discovery run.
// The managed status is unknown.
func Discover(ctx context.Context, sess *awsread.Session) (inventory.Inventory, error) {
	if err := validate(ctx, sess); err != nil {
		return inventory.Inventory{}, err
	}
	caller, err := sess.Caller(ctx)
	if err != nil {
		return inventory.Inventory{}, fmt.Errorf("discover roles: %w", err)
	}
	return collect(ctx, newAPI(sess), caller.AccountID, caller.Region)
}

// newAPI builds the IAM client from the read-only session.
func newAPI(sess *awsread.Session) api {
	return awsiam.NewFromConfig(sess.Config())
}

func validate(ctx context.Context, sess *awsread.Session) error {
	if sess == nil {
		return fmt.Errorf("discover roles: %w", ErrNilSession)
	}
	if ctx == nil {
		return fmt.Errorf("discover roles: %w", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("discover roles: %w", err)
	}
	return nil
}

func collect(ctx context.Context, client api, account, region string) (inventory.Inventory, error) {
	region = strings.TrimSpace(region)
	if region == "" {
		return inventory.Inventory{}, fmt.Errorf("discover roles: %w", errEmptyRegion)
	}
	listed, err := listRoles(ctx, client)
	if err != nil {
		return inventory.Inventory{}, err
	}
	var found []role
	for _, item := range listed {
		one, err := oneRole(ctx, client, account, region, item)
		if err != nil {
			return inventory.Inventory{}, err
		}
		found = append(found, one)
	}
	slices.SortFunc(found, func(a, b role) int {
		return strings.Compare(a.id, b.id)
	})
	resources := make([]inventory.Resource, 0, len(found))
	for _, item := range found {
		resources = append(resources, item.asResource())
	}
	return inventory.Inventory{Resources: resources}, nil
}

func listRoles(ctx context.Context, client api) ([]iamtypes.Role, error) {
	var roles []iamtypes.Role
	seen := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.ListRoles(ctx, &awsiam.ListRolesInput{Marker: marker})
		if err != nil {
			return nil, fmt.Errorf("discover roles: list roles: %w", err)
		}
		if out == nil {
			return nil, errors.New("discover roles: list roles returned no output")
		}
		roles = append(roles, out.Roles...)
		next, more, err := nextMarker(seen, out.IsTruncated, out.Marker)
		if err != nil {
			return nil, fmt.Errorf("discover roles: %w", err)
		}
		if !more {
			return roles, nil
		}
		marker = aws.String(next)
	}
}

func oneRole(ctx context.Context, client api, account, region string, item iamtypes.Role) (role, error) {
	name := strings.TrimSpace(aws.ToString(item.RoleName))
	if name == "" {
		return role{}, errors.New("discover roles: role name is empty")
	}
	arn := strings.TrimSpace(aws.ToString(item.Arn))
	if arn == "" {
		return role{}, fmt.Errorf("discover roles: role %q ARN is empty", name)
	}
	path := strings.TrimSpace(aws.ToString(item.Path))
	one := role{
		id:      name,
		arn:     arn,
		account: account,
		region:  region,
		path:    path,
	}
	if serviceLinked(path) {
		one.outOfScope = true
		trust, err := decodeDocument(aws.ToString(item.AssumeRolePolicyDocument))
		if err != nil {
			return role{}, fmt.Errorf("discover roles: role %q: %w", name, err)
		}
		one.trustPolicy = trust
		return one, nil
	}
	trust, err := readTrust(ctx, client, name)
	if err != nil {
		return role{}, err
	}
	attached, err := readAttached(ctx, client, name)
	if err != nil {
		return role{}, err
	}
	inline, err := readInline(ctx, client, name)
	if err != nil {
		return role{}, err
	}
	one.trustPolicy = trust
	one.attached = attached
	one.inline = inline
	return one, nil
}

func (r role) asResource() inventory.Resource {
	var attrs map[string]string
	attrs = addString(attrs, "path", r.path)
	if r.outOfScope {
		attrs = addString(attrs, "out_of_scope", "true")
	} else {
		attrs = addString(attrs, "out_of_scope", "false")
	}
	attrs = addString(attrs, "trust_policy", r.trustPolicy)
	if !r.outOfScope {
		attrs = addString(attrs, "attached_policy_count", strconv.Itoa(len(r.attached)))
		for i, policy := range r.attached {
			n := strconv.Itoa(i + 1)
			attrs = addString(attrs, "attached_policy_"+n+"_name", policy.Name)
			attrs = addString(attrs, "attached_policy_"+n+"_arn", policy.ARN)
			attrs = addString(attrs, "attached_policy_"+n+"_document", policy.Document)
		}
		attrs = addString(attrs, "inline_policy_count", strconv.Itoa(len(r.inline)))
		for i, policy := range r.inline {
			n := strconv.Itoa(i + 1)
			attrs = addString(attrs, "inline_policy_"+n+"_name", policy.Name)
			attrs = addString(attrs, "inline_policy_"+n+"_document", policy.Document)
		}
	}
	return inventory.Resource{
		Type:       TypeRole,
		ID:         r.id,
		ARN:        r.arn,
		Account:    r.account,
		Region:     r.region,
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

func serviceLinked(path string) bool {
	return strings.HasPrefix(path, serviceLinkedPrefix)
}

func readTrust(ctx context.Context, client api, name string) (string, error) {
	out, err := client.GetRole(ctx, &awsiam.GetRoleInput{RoleName: aws.String(name)})
	if err != nil {
		return "", fmt.Errorf("discover roles: read role %q: %w", name, err)
	}
	if out == nil || out.Role == nil {
		return "", fmt.Errorf("discover roles: read role %q returned no output", name)
	}
	trust, err := decodeDocument(aws.ToString(out.Role.AssumeRolePolicyDocument))
	if err != nil {
		return "", fmt.Errorf("discover roles: role %q: %w", name, err)
	}
	if trust == "" {
		return "", fmt.Errorf("discover roles: role %q trust policy is empty", name)
	}
	return trust, nil
}

func readAttached(ctx context.Context, client api, name string) ([]attachedPolicy, error) {
	var policies []attachedPolicy
	seen := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.ListAttachedRolePolicies(ctx, &awsiam.ListAttachedRolePoliciesInput{
			RoleName: aws.String(name),
			Marker:   marker,
		})
		if err != nil {
			return nil, fmt.Errorf("discover roles: list attached policies %q: %w", name, err)
		}
		if out == nil {
			return nil, fmt.Errorf("discover roles: list attached policies %q returned no output", name)
		}
		for _, item := range out.AttachedPolicies {
			policy, err := oneAttached(ctx, client, name, item)
			if err != nil {
				return nil, err
			}
			policies = append(policies, policy)
		}
		next, more, err := nextMarker(seen, out.IsTruncated, out.Marker)
		if err != nil {
			return nil, fmt.Errorf("discover roles: role %q: %w", name, err)
		}
		if !more {
			break
		}
		marker = aws.String(next)
	}
	slices.SortFunc(policies, func(a, b attachedPolicy) int {
		return strings.Compare(a.Name, b.Name)
	})
	if policies == nil {
		return []attachedPolicy{}, nil
	}
	return policies, nil
}

func oneAttached(ctx context.Context, client api, roleName string, item iamtypes.AttachedPolicy) (attachedPolicy, error) {
	policyName := strings.TrimSpace(aws.ToString(item.PolicyName))
	policyARN := strings.TrimSpace(aws.ToString(item.PolicyArn))
	if policyName == "" {
		return attachedPolicy{}, fmt.Errorf("discover roles: role %q policy name is empty", roleName)
	}
	if policyARN == "" {
		return attachedPolicy{}, fmt.Errorf("discover roles: role %q policy %q ARN is empty", roleName, policyName)
	}
	policy, err := client.GetPolicy(ctx, &awsiam.GetPolicyInput{PolicyArn: aws.String(policyARN)})
	if err != nil {
		return attachedPolicy{}, fmt.Errorf("discover roles: read policy %q: %w", policyARN, err)
	}
	if policy == nil || policy.Policy == nil {
		return attachedPolicy{}, fmt.Errorf("discover roles: read policy %q returned no output", policyARN)
	}
	version := strings.TrimSpace(aws.ToString(policy.Policy.DefaultVersionId))
	if version == "" {
		return attachedPolicy{}, fmt.Errorf("discover roles: policy %q version is empty", policyARN)
	}
	doc, err := readPolicyVersion(ctx, client, policyARN, version)
	if err != nil {
		return attachedPolicy{}, err
	}
	return attachedPolicy{Name: policyName, ARN: policyARN, Document: doc}, nil
}

func readPolicyVersion(ctx context.Context, client api, policyARN, version string) (string, error) {
	out, err := client.GetPolicyVersion(ctx, &awsiam.GetPolicyVersionInput{
		PolicyArn: aws.String(policyARN),
		VersionId: aws.String(version),
	})
	if err != nil {
		return "", fmt.Errorf("discover roles: read policy version %q: %w", policyARN, err)
	}
	if out == nil || out.PolicyVersion == nil {
		return "", fmt.Errorf("discover roles: read policy version %q returned no output", policyARN)
	}
	doc, err := decodeDocument(aws.ToString(out.PolicyVersion.Document))
	if err != nil {
		return "", fmt.Errorf("discover roles: policy %q: %w", policyARN, err)
	}
	if doc == "" {
		return "", fmt.Errorf("discover roles: policy %q document is empty", policyARN)
	}
	return doc, nil
}

func readInline(ctx context.Context, client api, name string) ([]inlinePolicy, error) {
	var policies []inlinePolicy
	seen := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.ListRolePolicies(ctx, &awsiam.ListRolePoliciesInput{
			RoleName: aws.String(name),
			Marker:   marker,
		})
		if err != nil {
			return nil, fmt.Errorf("discover roles: list inline policies %q: %w", name, err)
		}
		if out == nil {
			return nil, fmt.Errorf("discover roles: list inline policies %q returned no output", name)
		}
		for _, policyName := range out.PolicyNames {
			policy, err := oneInline(ctx, client, name, policyName)
			if err != nil {
				return nil, err
			}
			policies = append(policies, policy)
		}
		next, more, err := nextMarker(seen, out.IsTruncated, out.Marker)
		if err != nil {
			return nil, fmt.Errorf("discover roles: role %q: %w", name, err)
		}
		if !more {
			break
		}
		marker = aws.String(next)
	}
	slices.SortFunc(policies, func(a, b inlinePolicy) int {
		return strings.Compare(a.Name, b.Name)
	})
	if policies == nil {
		return []inlinePolicy{}, nil
	}
	return policies, nil
}

func oneInline(ctx context.Context, client api, roleName, policyName string) (inlinePolicy, error) {
	policyName = strings.TrimSpace(policyName)
	if policyName == "" {
		return inlinePolicy{}, fmt.Errorf("discover roles: role %q inline policy name is empty", roleName)
	}
	out, err := client.GetRolePolicy(ctx, &awsiam.GetRolePolicyInput{
		RoleName:   aws.String(roleName),
		PolicyName: aws.String(policyName),
	})
	if err != nil {
		return inlinePolicy{}, fmt.Errorf("discover roles: read inline policy %q %q: %w", roleName, policyName, err)
	}
	if out == nil {
		return inlinePolicy{}, fmt.Errorf("discover roles: read inline policy %q %q returned no output", roleName, policyName)
	}
	doc, err := decodeDocument(aws.ToString(out.PolicyDocument))
	if err != nil {
		return inlinePolicy{}, fmt.Errorf("discover roles: role %q policy %q: %w", roleName, policyName, err)
	}
	if doc == "" {
		return inlinePolicy{}, fmt.Errorf("discover roles: role %q policy %q document is empty", roleName, policyName)
	}
	return inlinePolicy{Name: policyName, Document: doc}, nil
}

// decodeDocument returns the policy text.
// IAM returns a URL-encoded policy document.
// An empty raw value returns an empty document.
func decodeDocument(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	decoded, err := url.QueryUnescape(raw)
	if err != nil {
		return "", fmt.Errorf("decode policy document: %w", err)
	}
	return strings.TrimSpace(decoded), nil
}

func nextMarker(seen map[string]struct{}, more bool, marker *string) (string, bool, error) {
	if !more {
		return "", false, nil
	}
	next := strings.TrimSpace(aws.ToString(marker))
	if next == "" {
		return "", false, errors.New("page marker is empty")
	}
	if _, ok := seen[next]; ok {
		return "", false, errors.New("page marker repeats")
	}
	seen[next] = struct{}{}
	return next, true, nil
}
