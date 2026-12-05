package catalog_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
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
	if !ok || len(subnet.Inputs) != 0 {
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
						Inputs:  []catalog.Input{{From: "id", To: "name"}},
					},
				},
			},
			want: catalog.ErrRawField,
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
		inTestData := rel == "testdata" || strings.HasPrefix(rel, "testdata"+string(filepath.Separator))
		if !inTestData && (strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")) {
			t.Errorf("module source file %s", path)
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(text), "\u2014") {
			t.Errorf("em dash in %s", path)
		}
		if strings.Contains(string(text), "res"+"ource "+string('"')) {
			t.Errorf("terraform resource block in %s", path)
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
				{From: "attribute:cidr_block", To: "cidr"},
				{From: "attribute:instance_tenancy", To: "instance_tenancy"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		network.TypeSubnet: {
			Address: "aws_subnet.this",
			Reason:  "The vpc module v6.9.0 creates aws_subnet.public, aws_subnet.private, aws_subnet.database, aws_subnet.redshift, aws_subnet.elasticache, aws_subnet.intra, and aws_subnet.outpost. Each resource uses count. There is no module for one subnet.",
		},
		network.TypeRouteTable: {
			Address: "aws_route_table.this",
			Reason:  "The vpc module v6.9.0 creates aws_route_table.public, aws_route_table.private, aws_route_table.database, aws_route_table.redshift, aws_route_table.elasticache, and aws_route_table.intra. Each resource uses count. There is no module for one route table.",
		},
		network.TypeInternetGateway: {
			Address: "aws_internet_gateway.this",
			Reason:  "The vpc module v6.9.0 creates aws_internet_gateway.this[0] only as part of the network. There is no module for one internet gateway.",
		},
		network.TypeNATGateway: {
			Address: "aws_nat_gateway.this",
			Reason:  "The vpc module v6.9.0 creates aws_nat_gateway.this with count. The count is not always one. There is no module for one NAT gateway.",
		},
		network.TypeSecurityGroup: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-security-group.git",
			Version: "v6.0.0",
			Address: "aws_security_group.this[0]",
			Inputs: []catalog.Input{
				{From: "attribute:group_name", To: "name"},
				{From: "attribute:description", To: "description"},
				{From: "link:" + network.RelationMemberOf + ":" + network.TypeVPC, To: "vpc_id"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		s3.TypeBucket: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-s3-bucket.git",
			Version: "v5.18.0",
			Address: "aws_s3_bucket.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "bucket"},
				{From: "attribute:versioning", To: "versioning"},
				{From: "attribute:bucket_policy", To: "policy"},
				{From: "attribute:block_public_acls", To: "block_public_acls"},
				{From: "attribute:ignore_public_acls", To: "ignore_public_acls"},
				{From: "attribute:block_public_policy", To: "block_public_policy"},
				{From: "attribute:restrict_public_buckets", To: "restrict_public_buckets"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		iam.TypeRole: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-iam.git//modules/iam-role",
			Version: "v6.12.0",
			Address: "aws_iam_role.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name"},
				{From: "attribute:path", To: "path"},
				{From: "attribute:trust_policy", To: "override_trust_policy_documents"},
				{From: "tags", To: "tags"},
			},
		},
		ecs.TypeCluster: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/cluster",
			Version: "v7.7.0",
			Address: "aws_ecs_cluster.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		ecs.TypeService: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-ecs.git//modules/service",
			Version: "v7.7.0",
			Address: "aws_ecs_service.this[0]",
			Inputs: []catalog.Input{
				{From: "attribute:launch_type", To: "launch_type"},
				{From: "attribute:desired_count", To: "desired_count"},
				{From: "attribute:assign_public_ip", To: "assign_public_ip"},
				{From: "attribute:task_definition", To: "task_definition_arn"},
				{From: "link:" + network.RelationUses + ":" + network.TypeSubnet, To: "subnet_ids"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		ecs.TypeTaskDefinition: {
			Address: "aws_ecs_task_definition.this",
			Reason:  "The ecs service module creates aws_ecs_task_definition.this[0] only together with a service. The container-definition module does not declare aws_ecs_task_definition. There is no module for one task definition.",
		},
		alb.TypeLoadBalancer: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-alb.git",
			Version: "v10.5.1",
			Address: "aws_lb.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name"},
				{From: "attribute:scheme", To: "internal"},
				{From: "attribute:ip_address_type", To: "ip_address_type"},
				{From: "attribute:type", To: "load_balancer_type"},
				{From: "link:" + network.RelationMemberOf + ":" + network.TypeVPC, To: "vpc_id"},
				{From: "link:" + network.RelationUses + ":" + network.TypeSubnet, To: "subnets"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		alb.TypeListener: {
			Address: "aws_lb_listener.this",
			Reason:  "The alb module v10.5.1 creates aws_lb_listener.this with for_each. The key is chosen by the caller. There is no single address for one listener.",
		},
		alb.TypeTargetGroup: {
			Address: "aws_lb_target_group.this",
			Reason:  "The alb module v10.5.1 creates aws_lb_target_group.this with for_each. The key is chosen by the caller. There is no single address for one target group.",
		},
		rds.TypeDBInstance: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_instance",
			Version: "v7.2.2",
			Address: "aws_db_instance.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "identifier"},
				{From: "attribute:class", To: "instance_class"},
				{From: "attribute:engine", To: "engine"},
				{From: "attribute:engine_version", To: "engine_version"},
				{From: "attribute:master_username", To: "username"},
				{From: "attribute:allocated_storage", To: "allocated_storage"},
				{From: "attribute:backup_retention_period", To: "backup_retention_period"},
				{From: "attribute:publicly_accessible", To: "publicly_accessible"},
				{From: "attribute:storage_encrypted", To: "storage_encrypted"},
				{From: "attribute:multi_az", To: "multi_az"},
				{From: "attribute:deletion_protection", To: "deletion_protection"},
				{From: "attribute:kms_key_id", To: "kms_key_id"},
				{From: "attribute:availability_zone", To: "availability_zone"},
				{From: "attribute:db_subnet_group", To: "db_subnet_group_name"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
		},
		rds.TypeDBSubnetGroup: {
			Source:  "https://github.com/terraform-aws-modules/terraform-aws-rds.git//modules/db_subnet_group",
			Version: "v7.2.2",
			Address: "aws_db_subnet_group.this[0]",
			Inputs: []catalog.Input{
				{From: "id", To: "name"},
				{From: "attribute:description", To: "description"},
				{From: "link:" + network.RelationUses + ":" + network.TypeSubnet, To: "subnet_ids"},
				{From: "region", To: "region"},
				{From: "tags", To: "tags"},
			},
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
