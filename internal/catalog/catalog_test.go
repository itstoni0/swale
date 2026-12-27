package catalog_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/discover/iam"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/rds"
	"github.com/itstoni0/swale/internal/discover/s3"
)

func TestPublicCoversDiscoveryTypes(t *testing.T) {
	got := catalog.Public()
	if err := catalog.Validate(got); err != nil {
		t.Fatalf("validate public catalog: %v", err)
	}
	if got.Name != catalog.NamePublic {
		t.Fatalf("public catalog name = %q", got.Name)
	}
	want := publicEntries()
	if len(got.Entries) != len(want) {
		t.Fatalf("public catalog has %d types, discovery has %d", len(got.Entries), len(want))
	}
	for resourceType, entry := range want {
		gotEntry, ok := got.Lookup(resourceType)
		if !ok {
			t.Fatalf("public catalog has no %s", resourceType)
		}
		if !reflect.DeepEqual(gotEntry, entry) {
			t.Fatalf("public catalog entry %s = %#v, want %#v", resourceType, gotEntry, entry)
		}
	}
}

func TestPublicCopyIsIndependent(t *testing.T) {
	first := catalog.Public()
	first.Name = "changed"
	first.Entries[network.TypeVPC] = catalog.Entry{Address: "aws_vpc.other"}
	entry, ok := first.Lookup(network.TypeSubnet)
	if !ok {
		t.Fatal("subnet entry is missing")
	}
	entry.Inputs = append(entry.Inputs, catalog.Input{From: "id", To: "name"})
	second := catalog.Public()
	if second.Name != catalog.NamePublic {
		t.Fatalf("public catalog name = %q", second.Name)
	}
	vpc, ok := second.Lookup(network.TypeVPC)
	if !ok || vpc.Address != "aws_vpc.this[0]" {
		t.Fatalf("vpc address = %#v", vpc)
	}
	subnet, ok := second.Lookup(network.TypeSubnet)
	if !ok || len(subnet.Inputs) != len(entry.Inputs)-1 {
		t.Fatalf("subnet inputs = %#v", subnet.Inputs)
	}
}

func TestLookupMissesUnknownType(t *testing.T) {
	_, ok := catalog.Public().Lookup("aws_kms_key")
	if ok {
		t.Fatal("lookup found aws_kms_key")
	}
}

func TestGruntworkStoresSourcesOnly(t *testing.T) {
	// This test does not download Gruntwork module source.
	got := catalog.Gruntwork()
	if err := catalog.Validate(got); err != nil {
		t.Fatalf("validate gruntwork catalog: %v", err)
	}
	if got.Name != catalog.NameGruntwork {
		t.Fatalf("gruntwork catalog name = %q", got.Name)
	}
	want := map[string]catalog.Entry{
		network.TypeVPC: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-vpc.git//modules/vpc-app",
			Version: "v0.30.0",
			Reason:  gruntworkReason,
		},
		s3.TypeBucket: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-security.git//modules/private-s3-bucket",
			Version: "v1.9.0",
			Reason:  gruntworkReason,
		},
		iam.TypeRole: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-security.git//modules/custom-iam-entity",
			Version: "v1.9.0",
			Reason:  gruntworkReason,
		},
		ecs.TypeCluster: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-ecs.git//modules/ecs-cluster",
			Version: "v1.4.2",
			Reason:  gruntworkReason,
		},
		ecs.TypeService: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-ecs.git//modules/ecs-service",
			Version: "v1.4.2",
			Reason:  gruntworkReason,
		},
		ecs.TypeTaskDefinition: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-ecs.git//modules/ecs-task-definition",
			Version: "v1.4.2",
			Reason:  gruntworkReason,
		},
		alb.TypeLoadBalancer: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-load-balancer.git//modules/alb",
			Version: "v1.3.2",
			Reason:  gruntworkReason,
		},
		rds.TypeDBInstance: {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-data-storage.git//modules/rds",
			Version: "v1.5.0",
			Reason:  gruntworkReason,
		},
	}
	if len(got.Entries) != len(want) {
		t.Fatalf("gruntwork catalog has %d types, want %d", len(got.Entries), len(want))
	}
	for resourceType, entry := range want {
		gotEntry, ok := got.Lookup(resourceType)
		if !ok {
			t.Fatalf("gruntwork catalog has no %s", resourceType)
		}
		if gotEntry.Address != "" || len(gotEntry.Inputs) != 0 {
			t.Fatalf("gruntwork entry %s stores more than a source: %#v", resourceType, gotEntry)
		}
		if !reflect.DeepEqual(gotEntry, entry) {
			t.Fatalf("gruntwork entry %s = %#v, want %#v", resourceType, gotEntry, entry)
		}
	}
}

func TestValidateRejectsMissingVersion(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			network.TypeVPC: {
				Source:  "https://example.com/vpc.git",
				Address: "aws_vpc.this[0]",
			},
		},
	}
	err := catalog.Validate(mapping)
	if !errors.Is(err, catalog.ErrNoVersion) {
		t.Fatalf("error = %v, want %v", err, catalog.ErrNoVersion)
	}
}

func TestValidateRejectsVersionRange(t *testing.T) {
	versions := []string{
		"~> 1.2.3",
		">= 1.0.0",
		"1.2.*",
		"v1.2",
		"latest",
		"v1.2.3-beta",
		"01.2.3",
		"v1.2.3 ",
	}
	for _, version := range versions {
		t.Run(version, func(t *testing.T) {
			mapping := catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: version,
						Address: "aws_vpc.this[0]",
					},
				},
			}
			err := catalog.Validate(mapping)
			if !errors.Is(err, catalog.ErrVersionRange) {
				t.Fatalf("error = %v, want %v", err, catalog.ErrVersionRange)
			}
		})
	}
}

func TestValidateAcceptsExactVersionWithoutV(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			"aws_kms_key": {
				Source:  "https://example.com/kms.git",
				Version: "1.2.3",
				Address: "aws_kms_key.this[0]",
				Inputs: []catalog.Input{
					{From: "arn", To: "key_arn"},
					{From: "account", To: "account_id"},
				},
			},
		},
	}
	if err := catalog.Validate(mapping); err != nil {
		t.Fatalf("validate exact version: %v", err)
	}
}

func TestValidateRejectsBadEntries(t *testing.T) {
	tests := []struct {
		name    string
		mapping catalog.Mapping
		want    error
	}{
		{
			name: "no name",
			mapping: catalog.Mapping{
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Address: "aws_vpc.this", Reason: "raw"},
				},
			},
			want: catalog.ErrNoName,
		},
		{
			name: "blank name",
			mapping: catalog.Mapping{
				Name: " ",
			},
			want: catalog.ErrNoName,
		},
		{
			name: "empty type",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					"": {Address: "aws_vpc.this", Reason: "raw"},
				},
			},
			want: catalog.ErrEmptyType,
		},
		{
			name: "blank type",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					" ": {Address: "aws_vpc.this", Reason: "raw"},
				},
			},
			want: catalog.ErrEmptyType,
		},
		{
			name: "blank source",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Source: " ", Address: "aws_vpc.this", Reason: "raw"},
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "raw version",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Version: "v1.2.3", Address: "aws_vpc.this", Reason: "raw"},
				},
			},
			want: catalog.ErrRawField,
		},
		{
			name: "raw input",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Address: "aws_vpc.this",
						Reason:  "raw",
						Inputs:  []catalog.Input{{From: "id", To: "invalid field"}},
					},
				},
			},
			want: catalog.ErrBadInput,
		},
		{
			name: "raw no reason",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Address: "aws_vpc.this"},
				},
			},
			want: catalog.ErrNoReason,
		},
		{
			name: "raw blank reason",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Address: "aws_vpc.this", Reason: " "},
				},
			},
			want: catalog.ErrNoReason,
		},
		{
			name: "raw no address",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Reason: "raw"},
				},
			},
			want: catalog.ErrNoAddress,
		},
		{
			name: "address type mismatch",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Address: "aws_subnet.this", Reason: "raw"},
				},
			},
			want: catalog.ErrBadAddress,
		},
		{
			name: "address index",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Address: "aws_vpc.this[1]", Reason: "raw"},
				},
			},
			want: catalog.ErrBadAddress,
		},
		{
			name: "source with space",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry(" https://example.com/vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "source with ref",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https://example.com/vpc.git?ref=v1.2.3", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "source file",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https://example.com/main.tf", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "file url",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("file:///tmp/vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "absolute path",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("/tmp/vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "relative path",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("./vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "http source",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("http://example.com/vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "empty https source",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https://", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "https slash source",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https:///example.com/vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "https dot source",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https://.example.com/vpc.git", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "source is not git",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https://example.com/module", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "empty git source",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("git::", "v1.2.3", "aws_vpc.this[0]"),
				},
			},
			want: catalog.ErrBadSource,
		},
		{
			name: "source only no reason",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {Source: "https://example.com/vpc.git", Version: "v1.2.3"},
				},
			},
			want: catalog.ErrNoReason,
		},
		{
			name: "source only input",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Reason:  "no address",
						Inputs:  []catalog.Input{{From: "id", To: "name"}},
					},
				},
			},
			want: catalog.ErrSourceOnlyInput,
		},
		{
			name: "module bad address",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: moduleEntry("https://example.com/vpc.git", "v1.2.3", "aws_subnet.this"),
				},
			},
			want: catalog.ErrBadAddress,
		},
		{
			name: "module reason",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Reason:  "not needed",
					},
				},
			},
			want: catalog.ErrReason,
		},
		{
			name: "bad input from",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Inputs:  []catalog.Input{{From: "name", To: "name"}},
					},
				},
			},
			want: catalog.ErrBadInput,
		},
		{
			name: "bad input to",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Inputs:  []catalog.Input{{From: "id", To: "Name"}},
					},
				},
			},
			want: catalog.ErrBadInput,
		},
		{
			name: "duplicate from",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Inputs: []catalog.Input{
							{From: "id", To: "name"},
							{From: "id", To: "other"},
						},
					},
				},
			},
			want: catalog.ErrDuplicateInput,
		},
		{
			name: "duplicate to",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Inputs: []catalog.Input{
							{From: "id", To: "name"},
							{From: "arn", To: "name"},
						},
					},
				},
			},
			want: catalog.ErrDuplicateInput,
		},
		{
			name:    "literal with from",
			mapping: typedMapping(catalog.Input{From: "id", To: "use_name_prefix", Type: catalog.TypeBool, Literal: "false"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "literal with convert",
			mapping: typedMapping(catalog.Input{To: "use_name_prefix", Type: catalog.TypeBool, Convert: catalog.ConvertBool, Literal: "false"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "literal with string type",
			mapping: typedMapping(catalog.Input{To: "use_name_prefix", Type: catalog.TypeString, Literal: "false"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "literal with empty type",
			mapping: typedMapping(catalog.Input{To: "use_name_prefix", Literal: "false"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "literal text",
			mapping: typedMapping(catalog.Input{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "no"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "bad type",
			mapping: typedMapping(catalog.Input{From: "id", To: "name", Type: "object"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "unknown convert",
			mapping: typedMapping(catalog.Input{From: "id", To: "name", Convert: "guess"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "bool convert on string",
			mapping: typedMapping(catalog.Input{From: "attribute:flag", To: "flag", Type: catalog.TypeString, Convert: catalog.ConvertBool}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "bool convert on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "flag", Type: catalog.TypeBool, Convert: catalog.ConvertBool}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "number convert on bool",
			mapping: typedMapping(catalog.Input{From: "attribute:count", To: "count", Type: catalog.TypeBool, Convert: catalog.ConvertNumber}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "number convert on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "count", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "string map on attribute",
			mapping: typedMapping(catalog.Input{From: "attribute:tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "string map on list",
			mapping: typedMapping(catalog.Input{From: "tags", To: "tags", Type: catalog.TypeList, Convert: catalog.ConvertStringMap}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "name tag map on attribute",
			mapping: typedMapping(catalog.Input{From: "attribute:tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertNameTagMap}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "name tag map on list",
			mapping: typedMapping(catalog.Input{From: "tags", To: "tags", Type: catalog.TypeList, Convert: catalog.ConvertNameTagMap}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "versioning on string",
			mapping: typedMapping(catalog.Input{From: "attribute:versioning", To: "versioning", Type: catalog.TypeString, Convert: catalog.ConvertS3Versioning}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "versioning on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "versioning", Type: catalog.TypeMap, Convert: catalog.ConvertS3Versioning}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "json list on string",
			mapping: typedMapping(catalog.Input{From: "attribute:trust_policy", To: "docs", Type: catalog.TypeString, Convert: catalog.ConvertJSONList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "json list on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "docs", Type: catalog.TypeList, Convert: catalog.ConvertJSONList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "scheme convert on string",
			mapping: typedMapping(catalog.Input{From: "attribute:scheme", To: "internal", Type: catalog.TypeString, Convert: catalog.ConvertALBInternal}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "scheme convert on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "internal", Type: catalog.TypeBool, Convert: catalog.ConvertALBInternal}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "enabled convert on string",
			mapping: typedMapping(catalog.Input{From: "attribute:assign_public_ip", To: "assign_public_ip", Type: catalog.TypeString, Convert: catalog.ConvertEnabled}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "enabled convert on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "assign_public_ip", Type: catalog.TypeBool, Convert: catalog.ConvertEnabled}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "service name on arn",
			mapping: typedMapping(catalog.Input{From: "arn", To: "name", Convert: catalog.ConvertECSName}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "service name on bool",
			mapping: typedMapping(catalog.Input{From: "id", To: "name", Type: catalog.TypeBool, Convert: catalog.ConvertECSName}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "cluster ARN on id",
			mapping: typedMapping(catalog.Input{From: "id", To: "cluster_arn", Convert: catalog.ConvertECSCluster}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "cluster ARN on bool",
			mapping: typedMapping(catalog.Input{From: "attribute:cluster", To: "cluster_arn", Type: catalog.TypeBool, Convert: catalog.ConvertECSCluster}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "cluster ARN on other attribute",
			mapping: typedMapping(catalog.Input{From: "attribute:name", To: "cluster_arn", Type: catalog.TypeString, Convert: catalog.ConvertECSCluster}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "index list on attribute",
			mapping: typedMapping(catalog.Input{From: "attribute:security_group", To: "security_groups", Type: catalog.TypeList, Convert: catalog.ConvertIndexList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "index list on string",
			mapping: typedMapping(catalog.Input{From: "index:security_group", To: "security_groups", Type: catalog.TypeString, Convert: catalog.ConvertIndexList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "link list on attribute",
			mapping: typedMapping(catalog.Input{From: "attribute:vpc_id", To: "subnet_ids", Type: catalog.TypeList, Convert: catalog.ConvertLinkList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "link list on string",
			mapping: typedMapping(catalog.Input{From: "link:uses:aws_subnet", To: "subnet_ids", Type: catalog.TypeString, Convert: catalog.ConvertLinkList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "empty convert on bool",
			mapping: typedMapping(catalog.Input{From: "attribute:flag", To: "flag", Type: catalog.TypeBool}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "empty convert on tags",
			mapping: typedMapping(catalog.Input{From: "tags", To: "tags"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "empty convert on index",
			mapping: typedMapping(catalog.Input{From: "index:security_group", To: "security_groups"}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "empty convert on number",
			mapping: typedMapping(catalog.Input{From: "attribute:count", To: "count", Type: catalog.TypeNumber}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "bad index from",
			mapping: typedMapping(catalog.Input{From: "index:", To: "security_groups", Type: catalog.TypeList, Convert: catalog.ConvertIndexList}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "task revision not a string",
			mapping: typedMapping(catalog.Input{From: "attribute:task_definition", To: "task_definition_arn", Type: catalog.TypeList, Convert: catalog.ConvertECSTaskRevision}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "task revision from id",
			mapping: typedMapping(catalog.Input{From: "id", To: "task_definition_arn", Type: catalog.TypeString, Convert: catalog.ConvertECSTaskRevision}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "container insights not a list",
			mapping: typedMapping(catalog.Input{From: "attribute:container_insights", To: "setting", Type: catalog.TypeString, Convert: catalog.ConvertECSInsights}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "container insights from id",
			mapping: typedMapping(catalog.Input{From: "id", To: "setting", Type: catalog.TypeList, Convert: catalog.ConvertECSInsights}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "cluster configuration not a map",
			mapping: typedMapping(catalog.Input{From: "attribute:configuration", To: "configuration", Type: catalog.TypeList, Convert: catalog.ConvertECSConfig}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "cluster configuration from id",
			mapping: typedMapping(catalog.Input{From: "id", To: "configuration", Type: catalog.TypeMap, Convert: catalog.ConvertECSConfig}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "capacity provider strategy not a map",
			mapping: typedMapping(catalog.Input{From: "attribute:default_capacity_provider_strategy", To: "default_capacity_provider_strategy", Type: catalog.TypeList, Convert: catalog.ConvertECSStrategy}),
			want:    catalog.ErrBadInput,
		},
		{
			name:    "capacity provider strategy from id",
			mapping: typedMapping(catalog.Input{From: "id", To: "default_capacity_provider_strategy", Type: catalog.TypeMap, Convert: catalog.ConvertECSStrategy}),
			want:    catalog.ErrBadInput,
		},
		{
			name: "duplicate literal to",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Inputs: []catalog.Input{
							{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "false"},
							{From: "id", To: "use_name_prefix"},
						},
					},
				},
			},
			want: catalog.ErrDuplicateInput,
		},
		{
			name: "duplicate constant to",
			mapping: catalog.Mapping{
				Name: "user",
				Entries: map[string]catalog.Entry{
					network.TypeVPC: {
						Source:  "https://example.com/vpc.git",
						Version: "v1.2.3",
						Address: "aws_vpc.this[0]",
						Inputs: []catalog.Input{
							{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "false"},
							{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "true"},
						},
					},
				},
			},
			want: catalog.ErrDuplicateInput,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := catalog.Validate(test.mapping)
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestValidateAcceptsTypedInputs(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			network.TypeVPC: {
				Source:  "https://example.com/vpc.git",
				Version: "v1.2.3",
				Address: "aws_vpc.this[0]",
				Inputs: []catalog.Input{
					{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "false"},
					{To: "create", Type: catalog.TypeBool, Literal: "true"},
					{From: "attribute:flag", To: "flag", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
					{From: "attribute:count", To: "count", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
					{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
					{From: "attribute:versioning", To: "versioning", Type: catalog.TypeMap, Convert: catalog.ConvertS3Versioning},
					{From: "attribute:trust_policy", To: "docs", Type: catalog.TypeList, Convert: catalog.ConvertJSONList},
					{From: "attribute:scheme", To: "internal", Type: catalog.TypeBool, Convert: catalog.ConvertALBInternal},
					{From: "attribute:assign_public_ip", To: "assign_public_ip", Type: catalog.TypeBool, Convert: catalog.ConvertEnabled},
					{From: "id", To: "name", Type: catalog.TypeString, Convert: catalog.ConvertECSName},
					{From: "attribute:cluster", To: "cluster_arn", Type: catalog.TypeString, Convert: catalog.ConvertECSCluster},
					{From: "index:security_group", To: "security_groups", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
					{From: "index:attached_policy:arn", To: "policy_arns", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
					{From: "link:uses:aws_subnet", To: "subnet_ids", Type: catalog.TypeList, Convert: catalog.ConvertLinkList},
					{From: "link:member_of:aws_vpc", To: "vpc_id", Type: catalog.TypeString},
					{From: "attribute:cidr_block", To: "cidr", Type: catalog.TypeString},
					{From: "arn", To: "role_arn"},
					{From: "region", To: "region", Type: catalog.TypeString},
					{From: "account", To: "account_id"},
					{From: "attribute:container_insights", To: "setting", Type: catalog.TypeList, Convert: catalog.ConvertECSInsights},
					{From: "attribute:configuration", To: "configuration", Type: catalog.TypeMap, Convert: catalog.ConvertECSConfig},
					{From: "attribute:default_capacity_provider_strategy", To: "default_capacity_provider_strategy", Type: catalog.TypeMap, Convert: catalog.ConvertECSStrategy},
					{From: "attribute:task_definition", To: "task_definition_arn", Type: catalog.TypeString, Convert: catalog.ConvertECSTaskRevision},
				},
			},
		},
	}
	if err := catalog.Validate(mapping); err != nil {
		t.Fatalf("validate typed inputs: %v", err)
	}
}

func TestValidateRejectsBadChildren(t *testing.T) {
	good := catalog.Child{Address: "aws_s3_bucket_versioning.this[0]", When: "attribute:versioning"}
	tests := []struct {
		name  string
		entry catalog.Entry
		want  error
	}{
		{
			name:  "raw entry",
			entry: catalog.Entry{Address: "aws_s3_bucket.this", Reason: "raw", Children: []catalog.Child{good}},
			want:  catalog.ErrRawField,
		},
		{
			name:  "source only entry",
			entry: catalog.Entry{Source: "https://example.com/s3.git", Version: "v1.2.3", Reason: "source only", Children: []catalog.Child{good}},
			want:  catalog.ErrBadChild,
		},
		{
			name:  "empty address",
			entry: childEntry(catalog.Child{When: "attribute:versioning"}),
			want:  catalog.ErrBadChild,
		},
		{
			name:  "bad address",
			entry: childEntry(catalog.Child{Address: "aws_s3_bucket_versioning", When: "attribute:versioning"}),
			want:  catalog.ErrBadChild,
		},
		{
			name:  "parent address",
			entry: childEntry(catalog.Child{Address: "aws_s3_bucket.this[0]", When: "attribute:versioning"}),
			want:  catalog.ErrBadChild,
		},
		{
			name:  "duplicate address",
			entry: childEntry(good, catalog.Child{Address: good.Address, When: "attribute:mfa_delete"}),
			want:  catalog.ErrBadChild,
		},
		{
			name:  "switch with no when",
			entry: childEntry(catalog.Child{Address: good.Address, Switch: "attach"}),
			want:  catalog.ErrBadChild,
		},
		{
			name:  "when is not an attribute",
			entry: childEntry(catalog.Child{Address: good.Address, When: "id"}),
			want:  catalog.ErrBadChild,
		},
		{
			name:  "bad switch",
			entry: childEntry(catalog.Child{Address: good.Address, When: "attribute:versioning", Switch: "Bad Switch"}),
			want:  catalog.ErrBadChild,
		},
		{
			name: "switch is an input",
			entry: func() catalog.Entry {
				entry := childEntry(catalog.Child{Address: good.Address, When: "attribute:versioning", Switch: "bucket"})
				entry.Inputs = []catalog.Input{{From: "id", To: "bucket"}}
				return entry
			}(),
			want: catalog.ErrDuplicateInput,
		},
		{
			name: "duplicate switch",
			entry: childEntry(
				catalog.Child{Address: good.Address, When: "attribute:versioning", Switch: "attach"},
				catalog.Child{Address: "aws_s3_bucket_policy.this[0]", When: "attribute:bucket_policy", Switch: "attach"},
			),
			want: catalog.ErrDuplicateInput,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mapping := catalog.Mapping{Name: "user", Entries: map[string]catalog.Entry{s3.TypeBucket: test.entry}}
			err := catalog.Validate(mapping)
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestValidateAcceptsChildren(t *testing.T) {
	entry := childEntry(
		catalog.Child{Address: "aws_s3_bucket_versioning.this[0]", When: "attribute:versioning"},
		catalog.Child{Address: "aws_s3_bucket_policy.this[0]", When: "attribute:bucket_policy", Switch: "attach_policy"},
		// A child with no When is always imported.
		catalog.Child{Address: "aws_s3_bucket_ownership_controls.this[0]"},
	)
	entry.Inputs = []catalog.Input{{From: "id", To: "bucket"}}
	mapping := catalog.Mapping{Name: "user", Entries: map[string]catalog.Entry{s3.TypeBucket: entry}}
	if err := catalog.Validate(mapping); err != nil {
		t.Fatalf("validate children: %v", err)
	}
}

func TestLookupCopiesChildren(t *testing.T) {
	public := catalog.Public()
	entry, ok := public.Lookup(s3.TypeBucket)
	if !ok || len(entry.Children) == 0 {
		t.Fatalf("bucket entry = %#v", entry)
	}
	entry.Children[0].Address = "aws_s3_bucket_policy.other[0]"
	again, _ := public.Lookup(s3.TypeBucket)
	if again.Children[0].Address == entry.Children[0].Address {
		t.Fatal("lookup shares the children slice")
	}
}

func childEntry(children ...catalog.Child) catalog.Entry {
	return catalog.Entry{
		Source:   "https://example.com/s3.git",
		Version:  "v1.2.3",
		Address:  "aws_s3_bucket.this[0]",
		Children: children,
	}
}

func typedMapping(input catalog.Input) catalog.Mapping {
	return catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			network.TypeVPC: {
				Source:  "https://example.com/vpc.git",
				Version: "v1.2.3",
				Address: "aws_vpc.this[0]",
				Inputs:  []catalog.Input{input},
			},
		},
	}
}

func TestValidateAllowsEmptyCatalog(t *testing.T) {
	if err := catalog.Validate(catalog.Mapping{Name: "user"}); err != nil {
		t.Fatalf("validate empty catalog: %v", err)
	}
}

func TestMergeAddsTypeAndOverridesType(t *testing.T) {
	base := catalog.Public()
	userInputs := []catalog.Input{{From: "id", To: "name"}}
	user := catalog.Mapping{
		Name: "local",
		Entries: map[string]catalog.Entry{
			network.TypeVPC: {
				Source:  "https://example.com/vpc.git",
				Version: "9.9.9",
				Address: "aws_vpc.this[0]",
				Inputs:  userInputs,
			},
			"aws_kms_key": {
				Source:  "https://example.com/kms.git",
				Version: "v1.0.0",
				Address: "aws_kms_key.this",
			},
		},
	}
	got, err := catalog.Merge(base, user)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got.Name != catalog.NamePublic {
		t.Fatalf("merged name = %q", got.Name)
	}
	vpc, ok := got.Lookup(network.TypeVPC)
	if !ok || vpc.Source != "https://example.com/vpc.git" || vpc.Version != "9.9.9" {
		t.Fatalf("vpc entry = %#v", vpc)
	}
	kms, ok := got.Lookup("aws_kms_key")
	if !ok || kms.Source != "https://example.com/kms.git" || kms.Address != "aws_kms_key.this" {
		t.Fatalf("kms entry = %#v", kms)
	}
	subnet, ok := got.Lookup(network.TypeSubnet)
	if !ok || subnet.Address != "aws_subnet.this" {
		t.Fatalf("subnet entry = %#v", subnet)
	}
	if len(got.Entries) != len(base.Entries)+1 {
		t.Fatalf("merged types = %d, want %d", len(got.Entries), len(base.Entries)+1)
	}
	userInputs[0].To = "changed"
	vpc, _ = got.Lookup(network.TypeVPC)
	if vpc.Inputs[0].To != "name" {
		t.Fatalf("merged input changed with the user slice: %#v", vpc.Inputs)
	}
	original, _ := catalog.Public().Lookup(network.TypeVPC)
	if original.Source == user.Entries[network.TypeVPC].Source {
		t.Fatal("merge changed the public vpc source")
	}
}

func TestMergeKeepsBaseWhenUserIsEmpty(t *testing.T) {
	got, err := catalog.Merge(catalog.Public(), catalog.Mapping{})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	want := catalog.Public()
	if !reflect.DeepEqual(got, want) {
		t.Fatal("empty user merge changed the public catalog")
	}
}

func TestMergeRejectsInvalidResult(t *testing.T) {
	_, err := catalog.Merge(catalog.Mapping{}, catalog.Mapping{})
	if !errors.Is(err, catalog.ErrNoName) {
		t.Fatalf("error = %v, want %v", err, catalog.ErrNoName)
	}
	_, err = catalog.Merge(catalog.Mapping{Name: "user"}, catalog.Mapping{
		Entries: map[string]catalog.Entry{
			network.TypeVPC: {Source: "https://example.com/vpc.git", Address: "aws_vpc.this[0]"},
		},
	})
	if !errors.Is(err, catalog.ErrNoVersion) {
		t.Fatalf("error = %v, want %v", err, catalog.ErrNoVersion)
	}
}

func TestMergeOntoEmptyBase(t *testing.T) {
	got, err := catalog.Merge(catalog.Mapping{Name: "user"}, catalog.Mapping{
		Entries: map[string]catalog.Entry{
			"aws_kms_key": {
				Source:  "git::git@example.com:team/kms.git",
				Version: "v2.0.0",
				Address: "aws_kms_key.this[0]",
			},
		},
	})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	entry, ok := got.Lookup("aws_kms_key")
	if !ok || entry.Version != "v2.0.0" {
		t.Fatalf("kms entry = %#v", entry)
	}
}

// moduleDeclaration matches a block that module source has and that a generated root does not have.
var moduleDeclaration = regexp.MustCompile(`(?m)^\s*(?:variable|output)\s+"`)

func TestRepositoryHasNoModuleSource(t *testing.T) {
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		name := entry.Name()
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		// A golden root is the expected output of swale generate.
		// It calls a pinned module or declares one provider resource, and it is not module source.
		golden := strings.HasPrefix(relSlash, "internal/generate/testdata/golden/")
		if !golden && !strings.HasPrefix(relSlash, "testdata/") && (strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")) {
			t.Errorf("module source file %s", path)
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(text), "\u2014") {
			t.Errorf("em dash in %s", path)
		}
		// Each module declares a variable or an output, and a generated root never does.
		// This check thus finds module source in a golden directory.
		if golden && moduleDeclaration.Match(text) {
			t.Errorf("module source in the golden file %s", path)
		}
		// The root for the pipeline test holds only terraform_data, which is a part of Terraform.
		// The check still rejects a resource block in every other file.
		if strings.Contains(string(text), "res"+"ource "+string('"')) {
			if !golden && relSlash != "testdata/pipeline/main.tf" {
				t.Errorf("terraform resource block in %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repository: %v", err)
	}
}

func moduleEntry(source, version, address string) catalog.Entry {
	return catalog.Entry{Source: source, Version: version, Address: address}
}

func publicEntries() map[string]catalog.Entry {
	return map[string]catalog.Entry{
		network.TypeVPC: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-vpc.git",
			Version: "v6.9.0",
			Address: "aws_vpc.this[0]",
			Inputs: []catalog.Input{
				{From: "attribute:cidr_block", To: "cidr", Type: catalog.TypeString},
				{From: "attribute:enable_dns_hostnames", To: "enable_dns_hostnames", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:enable_dns_support", To: "enable_dns_support", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:instance_tenancy", To: "instance_tenancy", Type: catalog.TypeString},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertNameTagMap},
				{To: "manage_default_security_group", Type: catalog.TypeBool, Literal: "false"},
				{To: "manage_default_network_acl", Type: catalog.TypeBool, Literal: "false"},
				{To: "manage_default_route_table", Type: catalog.TypeBool, Literal: "false"},
			},
		},
		network.TypeSubnet: {
			Address: "aws_subnet.this",
			Inputs: []catalog.Input{
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "attribute:cidr_block", To: "cidr_block"},
				{From: "attribute:availability_zone", To: "availability_zone"},
				{From: "attribute:map_public_ip_on_launch", To: "map_public_ip_on_launch", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_subnet.public, aws_subnet.private, aws_subnet.database, aws_subnet.redshift, aws_subnet.elasticache, aws_subnet.intra, and aws_subnet.outpost. Each resource uses count. There is no module for one subnet.",
		},
		network.TypeRouteTable: {
			Address: "aws_route_table.this",
			Inputs: []catalog.Input{
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_route_table.public, aws_route_table.private, aws_route_table.database, aws_route_table.redshift, aws_route_table.elasticache, and aws_route_table.intra. Each resource uses count. There is no module for one route table.",
		},
		network.TypeInternetGateway: {
			Address: "aws_internet_gateway.this",
			Inputs: []catalog.Input{
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_internet_gateway.this[0] only as part of the network. There is no module for one internet gateway.",
		},
		network.TypeNATGateway: {
			Address: "aws_nat_gateway.this",
			Inputs: []catalog.Input{
				{From: "link:uses:aws_subnet", To: "subnet_id"},
				{From: "attribute:allocation_id", To: "allocation_id"},
				{From: "attribute:connectivity_type", To: "connectivity_type"},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The vpc module v6.9.0 creates aws_nat_gateway.this with count. The count is not always one. There is no module for one NAT gateway.",
		},
		network.TypeSecurityGroup: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-security-group.git",
			Version: "v6.0.0",
			Address: "aws_security_group.this[0]",
			Inputs: []catalog.Input{
				{From: "attribute:group_name", To: "name", Type: catalog.TypeString},
				{From: "attribute:description", To: "description", Type: catalog.TypeString},
				{From: "link:" + network.RelationMemberOf + ":" + network.TypeVPC, To: "vpc_id", Type: catalog.TypeString},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "false"},
				{To: "enable_exclusive_rules", Type: catalog.TypeBool, Literal: "false"},
			},
		},
		s3.TypeBucket: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-s3-bucket.git",
			Version: "v5.18.0",
			Address: "aws_s3_bucket.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "bucket", Type: catalog.TypeString},
				{From: "attribute:versioning", To: "versioning", Type: catalog.TypeMap, Convert: catalog.ConvertS3Versioning},
				{From: "attribute:bucket_policy", To: "policy", Type: catalog.TypeString},
				{From: "attribute:block_public_acls", To: "block_public_acls", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:ignore_public_acls", To: "ignore_public_acls", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:block_public_policy", To: "block_public_policy", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:restrict_public_buckets", To: "restrict_public_buckets", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{To: "skip_destroy_public_access_block", Type: catalog.TypeBool, Literal: "false"},
			},
			Children: []catalog.Child{
				{Address: "aws_s3_bucket_versioning.this[0]", When: "attribute:versioning"},
				{Address: "aws_s3_bucket_public_access_block.this[0]", When: "attribute:public_access_block", Switch: "attach_public_policy"},
				{Address: "aws_s3_bucket_policy.this[0]", When: "attribute:bucket_policy", Switch: "attach_policy"},
			},
		},
		iam.TypeRole: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-iam.git//modules/iam-role",
			Version: "v6.12.0",
			Address: "aws_iam_role.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name", Type: catalog.TypeString},
				{From: "index:attached_policy:arn", To: "policies", Type: catalog.TypeMap, Convert: catalog.ConvertIndexMap},
				{From: "attribute:path", To: "path", Type: catalog.TypeString},
				{From: "attribute:trust_policy", To: "override_trust_policy_documents", Type: catalog.TypeList, Convert: catalog.ConvertJSONList},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{To: "use_name_prefix", Type: catalog.TypeBool, Literal: "false"},
			},
		},
		ecs.TypeCluster: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/cluster",
			Version: "v7.7.0",
			Address: "aws_ecs_cluster.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name", Type: catalog.TypeString},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{From: "index:capacity_provider", To: "cluster_capacity_providers", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
				{From: "attribute:default_capacity_provider_strategy", To: "default_capacity_provider_strategy", Type: catalog.TypeMap, Convert: catalog.ConvertECSStrategy},
				{From: "attribute:container_insights", To: "setting", Type: catalog.TypeList, Convert: catalog.ConvertECSInsights},
				{From: "attribute:configuration", To: "configuration", Type: catalog.TypeMap, Convert: catalog.ConvertECSConfig},
				{To: "create_cloudwatch_log_group", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_task_exec_policy", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_infrastructure_iam_role", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_node_iam_instance_profile", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_security_group", Type: catalog.TypeBool, Literal: "false"},
			},
			Children: []catalog.Child{{Address: "aws_ecs_cluster_capacity_providers.this[0]"}},
		},
		ecs.TypeService: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/service",
			Version: "v7.7.0",
			Address: "aws_ecs_service.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name", Type: catalog.TypeString, Convert: catalog.ConvertECSName},
				{From: "attribute:load_balancer_bindings", To: "load_balancer", Type: catalog.TypeMap, Convert: catalog.ConvertBindings},
				{From: "attribute:launch_type", To: "launch_type", Type: catalog.TypeString},
				{From: "attribute:desired_count", To: "desired_count", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{From: "attribute:assign_public_ip", To: "assign_public_ip", Type: catalog.TypeBool, Convert: catalog.ConvertEnabled},
				{From: "attribute:task_definition", To: "task_definition_arn", Type: catalog.TypeString, Convert: catalog.ConvertECSTaskRevision},
				{From: "attribute:cluster", To: "cluster_arn", Type: catalog.TypeString, Convert: catalog.ConvertECSCluster},
				{From: "link:" + network.RelationUses + ":" + network.TypeSubnet, To: "subnet_ids", Type: catalog.TypeList, Convert: catalog.ConvertLinkList},
				{From: "index:security_group", To: "security_group_ids", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{To: "create_task_definition", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_task_exec_iam_role", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_task_exec_policy", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_tasks_iam_role", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_security_group", Type: catalog.TypeBool, Literal: "false"},
				{From: "attribute:enable_ecs_managed_tags", To: "enable_ecs_managed_tags", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:deployment_minimum_healthy_percent", To: "deployment_minimum_healthy_percent", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{From: "attribute:deployment_maximum_percent", To: "deployment_maximum_percent", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{To: "create_iam_role", Type: catalog.TypeBool, Literal: "false"},
				{To: "create_infrastructure_iam_role", Type: catalog.TypeBool, Literal: "false"},
				{To: "enable_autoscaling", Type: catalog.TypeBool, Literal: "false"},
				{To: "force_new_deployment", Type: catalog.TypeBool, Literal: "false"},
			},
		},
		ecs.TypeTaskDefinition: {
			Address: "aws_ecs_task_definition.this",
			Inputs: []catalog.Input{
				{From: "attribute:family", To: "family"},
				{From: "attribute:container_definitions", To: "container_definitions"},
				{From: "attribute:network_mode", To: "network_mode"},
				{From: "attribute:cpu", To: "cpu"},
				{From: "attribute:memory", To: "memory"},
				{From: "index:compatibility", To: "requires_compatibilities", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
				{From: "attribute:execution_role_arn", To: "execution_role_arn"},
				{From: "attribute:task_role_arn", To: "task_role_arn"},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The ecs service module creates aws_ecs_task_definition.this[0] only together with a service. The container-definition module does not declare aws_ecs_task_definition. There is no module for one task definition.",
		},
		alb.TypeLoadBalancer: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-alb.git",
			Version: "v10.5.1",
			Address: "aws_lb.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name", Type: catalog.TypeString},
				{From: "attribute:scheme", To: "internal", Type: catalog.TypeBool, Convert: catalog.ConvertALBInternal},
				{From: "attribute:ip_address_type", To: "ip_address_type", Type: catalog.TypeString},
				{From: "attribute:type", To: "load_balancer_type", Type: catalog.TypeString},
				{From: "link:" + network.RelationMemberOf + ":" + network.TypeVPC, To: "vpc_id", Type: catalog.TypeString},
				{From: "link:" + network.RelationUses + ":" + network.TypeSubnet, To: "subnets", Type: catalog.TypeList, Convert: catalog.ConvertLinkList},
				{From: "index:security_group", To: "security_groups", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{From: "attribute:deletion_protection", To: "enable_deletion_protection", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:drop_invalid_header_fields", To: "drop_invalid_header_fields", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{To: "create_security_group", Type: catalog.TypeBool, Literal: "false"},
			},
		},
		alb.TypeListener: {
			Address: "aws_lb_listener.this",
			Inputs: []catalog.Input{
				{From: "attribute:load_balancer_arn", To: "load_balancer_arn"},
				{From: "attribute:protocol", To: "protocol"},
				{From: "attribute:port", To: "port", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{From: "attribute:ssl_policy", To: "ssl_policy"},
				{From: "attribute:certificate_arn", To: "certificate_arn"},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The alb module v10.5.1 creates aws_lb_listener.this with for_each. The key is chosen by the caller. There is no single address for one listener.",
		},
		alb.TypeTargetGroup: {
			Address: "aws_lb_target_group.this",
			Inputs: []catalog.Input{
				{From: "id", To: "name"},
				{From: "link:member_of:aws_vpc", To: "vpc_id"},
				{From: "attribute:protocol", To: "protocol"},
				{From: "attribute:port", To: "port", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{From: "attribute:target_type", To: "target_type"},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The alb module v10.5.1 creates aws_lb_target_group.this with for_each. The key is chosen by the caller. There is no single address for one target group.",
		},
		rds.TypeDBInstance: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_instance",
			Version: "v7.2.2",
			Address: "aws_db_instance.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "identifier", Type: catalog.TypeString},
				{From: "attribute:class", To: "instance_class", Type: catalog.TypeString},
				{From: "attribute:engine", To: "engine", Type: catalog.TypeString},
				{From: "attribute:engine_version", To: "engine_version", Type: catalog.TypeString},
				{From: "attribute:master_username", To: "username", Type: catalog.TypeString},
				{From: "attribute:allocated_storage", To: "allocated_storage", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{From: "attribute:backup_retention_period", To: "backup_retention_period", Type: catalog.TypeNumber, Convert: catalog.ConvertNumber},
				{From: "attribute:publicly_accessible", To: "publicly_accessible", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:storage_encrypted", To: "storage_encrypted", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:multi_az", To: "multi_az", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:deletion_protection", To: "deletion_protection", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:kms_key_id", To: "kms_key_id", Type: catalog.TypeString},
				{From: "attribute:availability_zone", To: "availability_zone", Type: catalog.TypeString},
				{From: "attribute:db_subnet_group", To: "db_subnet_group_name", Type: catalog.TypeString},
				{From: "index:security_group", To: "vpc_security_group_ids", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
				{From: "region", To: "region", Type: catalog.TypeString},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				{From: "attribute:auto_minor_version_upgrade", To: "auto_minor_version_upgrade", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:copy_tags_to_snapshot", To: "copy_tags_to_snapshot", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{From: "attribute:iam_database_authentication_enabled", To: "iam_database_authentication_enabled", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				{To: "manage_master_user_password", Type: catalog.TypeBool, Literal: "false"},
				{To: "skip_final_snapshot", Type: catalog.TypeBool, Literal: "true"},
			},
		},
		rds.TypeDBSubnetGroup: {
			Address: "aws_db_subnet_group.this",
			Inputs: []catalog.Input{
				{From: "id", To: "name"},
				{From: "attribute:description", To: "description"},
				{From: "link:" + network.RelationUses + ":" + network.TypeSubnet, To: "subnet_ids", Type: catalog.TypeList, Convert: catalog.ConvertLinkList},
				{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
			},
			Reason: "The db_subnet_group module v7.2.2 always sets the Name tag to the group name. An import through the module changes each group that does not have this tag.",
		},
	}
}

const gruntworkReason = "The Gruntwork Library source is private. This entry stores the module source and the version. It does not store a resource address."

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
