// Package rds discovers RDS DB instances and DB subnet groups.
// The package calls RDS through an awsread session.
// The read-only check on that session refuses a write.
// Discover reads one account and one Region.
// Discover returns inventory resources.
// Discover does not store the resources.
// Discover does not record a master password.
// Discover does not record a secret ARN.
package rds

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsrds "github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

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

// These type names are the inventory resource types for RDS.
const (
	TypeDBInstance    = "aws_db_instance"
	TypeDBSubnetGroup = "aws_db_subnet_group"
)

// api is the RDS read API that Discover calls.
type api interface {
	DescribeDBInstances(context.Context, *awsrds.DescribeDBInstancesInput, ...func(*awsrds.Options)) (*awsrds.DescribeDBInstancesOutput, error)
	DescribeDBSubnetGroups(context.Context, *awsrds.DescribeDBSubnetGroupsInput, ...func(*awsrds.Options)) (*awsrds.DescribeDBSubnetGroupsOutput, error)
}

// Compile-time check: the SDK client implements api.
var _ api = (*awsrds.Client)(nil)

// Discover reads DB instances and DB subnet groups.
// Discover reads every API page.
// The result order is DB instance, then DB subnet group.
// Each group is sorted by ID.
// A DB instance links to its VPC, to its DB subnet group, and to each subnet.
// A DB subnet group links to its VPC and to each subnet.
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
		return nil, fmt.Errorf("discover databases: %w", err)
	}
	return collect(ctx, newAPI(sess), caller.AccountID, caller.Region)
}

// newAPI builds the RDS client from the read-only session.
func newAPI(sess *awsread.Session) api {
	return awsrds.NewFromConfig(sess.Config())
}

func validate(ctx context.Context, sess *awsread.Session) error {
	if sess == nil {
		return fmt.Errorf("discover databases: %w", ErrNilSession)
	}
	if ctx == nil {
		return fmt.Errorf("discover databases: %w", ErrNilContext)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("discover databases: %w", err)
	}
	return nil
}

func collect(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	region = strings.TrimSpace(region)
	if region == "" {
		return nil, fmt.Errorf("discover databases: %w", errEmptyRegion)
	}
	instances, err := readInstances(ctx, client, account, region)
	if err != nil {
		return nil, err
	}
	groups, err := readSubnetGroups(ctx, client, account, region)
	if err != nil {
		return nil, err
	}
	resources := make([]inventory.Resource, 0, len(instances)+len(groups))
	resources = append(resources, instances...)
	resources = append(resources, groups...)
	return resources, nil
}

func readInstances(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	raw, err := listInstances(ctx, client)
	if err != nil {
		return nil, err
	}
	var resources []inventory.Resource
	for _, item := range raw {
		res, ok := instanceResource(item, account, region)
		if !ok {
			continue
		}
		resources = append(resources, res)
	}
	sortByID(resources)
	return resources, nil
}

func listInstances(ctx context.Context, client api) ([]rdstypes.DBInstance, error) {
	var items []rdstypes.DBInstance
	seenToken := map[string]struct{}{}
	seenID := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.DescribeDBInstances(ctx, &awsrds.DescribeDBInstancesInput{Marker: marker})
		if err != nil {
			return nil, fmt.Errorf("discover databases: describe db instances: %w", err)
		}
		if out == nil {
			return nil, errors.New("discover databases: describe db instances returned no output")
		}
		for _, item := range out.DBInstances {
			id := strings.TrimSpace(aws.ToString(item.DBInstanceIdentifier))
			if id != "" {
				if _, ok := seenID[id]; ok {
					continue
				}
				seenID[id] = struct{}{}
			}
			items = append(items, item)
		}
		next, more, err := nextToken(seenToken, out.Marker)
		if err != nil {
			return nil, fmt.Errorf("discover databases: describe db instances: %w", err)
		}
		if !more {
			return items, nil
		}
		marker = aws.String(next)
	}
}

func instanceResource(item rdstypes.DBInstance, account, region string) (inventory.Resource, bool) {
	id := strings.TrimSpace(aws.ToString(item.DBInstanceIdentifier))
	if id == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeDBInstance, id, rdsARN(aws.ToString(item.DBInstanceArn), region, account, "db:"+id), account, region)
	res.Tags = tagMap(item.TagList)
	var attrs map[string]string
	attrs = addString(attrs, "class", strings.TrimSpace(aws.ToString(item.DBInstanceClass)))
	attrs = addString(attrs, "engine", strings.TrimSpace(aws.ToString(item.Engine)))
	attrs = addString(attrs, "engine_version", strings.TrimSpace(aws.ToString(item.EngineVersion)))
	attrs = addString(attrs, "status", strings.TrimSpace(aws.ToString(item.DBInstanceStatus)))
	attrs = addString(attrs, "master_username", strings.TrimSpace(aws.ToString(item.MasterUsername)))
	attrs = addString(attrs, "master_user_secret_status", masterSecretStatus(item.MasterUserSecret))
	attrs = addString(attrs, "read_replica_source", strings.TrimSpace(aws.ToString(item.ReadReplicaSourceDBInstanceIdentifier)))
	attrs = addString(attrs, "read_replica_source_cluster", strings.TrimSpace(aws.ToString(item.ReadReplicaSourceDBClusterIdentifier)))
	attrs = addString(attrs, "availability_zone", strings.TrimSpace(aws.ToString(item.AvailabilityZone)))
	attrs = addString(attrs, "kms_key_id", strings.TrimSpace(aws.ToString(item.KmsKeyId)))
	attrs = addEndpoint(attrs, item.Endpoint)
	attrs = addInt32(attrs, "allocated_storage", item.AllocatedStorage)
	attrs = addInt32(attrs, "backup_retention_period", item.BackupRetentionPeriod)
	attrs = addBool(attrs, "publicly_accessible", item.PubliclyAccessible)
	attrs = addBool(attrs, "storage_encrypted", item.StorageEncrypted)
	attrs = addBool(attrs, "multi_az", item.MultiAZ)
	attrs = addBool(attrs, "deletion_protection", item.DeletionProtection)
	attrs = addBool(attrs, "auto_minor_version_upgrade", item.AutoMinorVersionUpgrade)
	attrs = addBool(attrs, "iam_database_authentication_enabled", item.IAMDatabaseAuthenticationEnabled)
	attrs = addBool(attrs, "copy_tags_to_snapshot", item.CopyTagsToSnapshot)
	attrs = addList(attrs, "security_group", securityGroupIDs(item.VpcSecurityGroups))
	if item.DBSubnetGroup != nil {
		attrs = addString(attrs, "db_subnet_group", strings.TrimSpace(aws.ToString(item.DBSubnetGroup.DBSubnetGroupName)))
	}
	res.Attributes = attrs
	res.Links = instanceLinks(item)
	return res, true
}

// masterSecretStatus records the secret status.
// masterSecretStatus does not record the secret ARN.
func masterSecretStatus(secret *rdstypes.MasterUserSecret) string {
	if secret == nil {
		return ""
	}
	return strings.TrimSpace(aws.ToString(secret.SecretStatus))
}

func addEndpoint(attrs map[string]string, endpoint *rdstypes.Endpoint) map[string]string {
	if endpoint == nil {
		return attrs
	}
	attrs = addString(attrs, "endpoint_address", strings.TrimSpace(aws.ToString(endpoint.Address)))
	return addInt32(attrs, "endpoint_port", endpoint.Port)
}

func securityGroupIDs(items []rdstypes.VpcSecurityGroupMembership) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, aws.ToString(item.VpcSecurityGroupId))
	}
	return ids
}

func instanceLinks(item rdstypes.DBInstance) []inventory.Link {
	group := item.DBSubnetGroup
	if group == nil {
		return nil
	}
	var links []inventory.Link
	links = appendLink(links, network.RelationMemberOf, network.TypeVPC, strings.TrimSpace(aws.ToString(group.VpcId)))
	links = appendLink(links, network.RelationUses, TypeDBSubnetGroup, strings.TrimSpace(aws.ToString(group.DBSubnetGroupName)))
	for _, subnet := range subnetIDs(group.Subnets) {
		links = appendLink(links, network.RelationUses, network.TypeSubnet, subnet)
	}
	if len(links) == 0 {
		return nil
	}
	return links
}

func readSubnetGroups(ctx context.Context, client api, account, region string) ([]inventory.Resource, error) {
	raw, err := listSubnetGroups(ctx, client)
	if err != nil {
		return nil, err
	}
	var resources []inventory.Resource
	for _, item := range raw {
		res, ok := subnetGroupResource(item, account, region)
		if !ok {
			continue
		}
		resources = append(resources, res)
	}
	sortByID(resources)
	return resources, nil
}

func listSubnetGroups(ctx context.Context, client api) ([]rdstypes.DBSubnetGroup, error) {
	var items []rdstypes.DBSubnetGroup
	seenToken := map[string]struct{}{}
	seenName := map[string]struct{}{}
	var marker *string
	for {
		out, err := client.DescribeDBSubnetGroups(ctx, &awsrds.DescribeDBSubnetGroupsInput{Marker: marker})
		if err != nil {
			return nil, fmt.Errorf("discover databases: describe db subnet groups: %w", err)
		}
		if out == nil {
			return nil, errors.New("discover databases: describe db subnet groups returned no output")
		}
		for _, item := range out.DBSubnetGroups {
			name := strings.TrimSpace(aws.ToString(item.DBSubnetGroupName))
			if name != "" {
				if _, ok := seenName[name]; ok {
					continue
				}
				seenName[name] = struct{}{}
			}
			items = append(items, item)
		}
		next, more, err := nextToken(seenToken, out.Marker)
		if err != nil {
			return nil, fmt.Errorf("discover databases: describe db subnet groups: %w", err)
		}
		if !more {
			return items, nil
		}
		marker = aws.String(next)
	}
}

func subnetGroupResource(item rdstypes.DBSubnetGroup, account, region string) (inventory.Resource, bool) {
	name := strings.TrimSpace(aws.ToString(item.DBSubnetGroupName))
	if name == "" {
		return inventory.Resource{}, false
	}
	res := baseResource(TypeDBSubnetGroup, name, rdsARN(aws.ToString(item.DBSubnetGroupArn), region, account, "subgrp:"+name), account, region)
	var attrs map[string]string
	attrs = addString(attrs, "description", strings.TrimSpace(aws.ToString(item.DBSubnetGroupDescription)))
	attrs = addString(attrs, "status", strings.TrimSpace(aws.ToString(item.SubnetGroupStatus)))
	res.Attributes = attrs
	res.Links = groupLinks(item)
	return res, true
}

func groupLinks(item rdstypes.DBSubnetGroup) []inventory.Link {
	var links []inventory.Link
	links = appendLink(links, network.RelationMemberOf, network.TypeVPC, strings.TrimSpace(aws.ToString(item.VpcId)))
	for _, subnet := range subnetIDs(item.Subnets) {
		links = appendLink(links, network.RelationUses, network.TypeSubnet, subnet)
	}
	if len(links) == 0 {
		return nil
	}
	return links
}

func subnetIDs(subnets []rdstypes.Subnet) []string {
	ids := make([]string, 0, len(subnets))
	for _, subnet := range subnets {
		ids = append(ids, aws.ToString(subnet.SubnetIdentifier))
	}
	return cleanList(ids)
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

func rdsARN(apiARN, region, account, suffix string) string {
	apiARN = strings.TrimSpace(apiARN)
	if apiARN != "" {
		return apiARN
	}
	return "arn:aws:rds:" + region + ":" + account + ":" + suffix
}

func sortByID(resources []inventory.Resource) {
	slices.SortFunc(resources, func(a, b inventory.Resource) int {
		return strings.Compare(a.ID, b.ID)
	})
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

func addBool(attrs map[string]string, key string, value *bool) map[string]string {
	if value == nil {
		return attrs
	}
	text := "false"
	if *value {
		text = "true"
	}
	return addString(attrs, key, text)
}

func tagMap(tags []rdstypes.Tag) map[string]string {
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
