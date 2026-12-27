package generate_test

import (
	"encoding/json"
	"errors"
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
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
)

func TestGoldenFiles(t *testing.T) {
	tests := []struct {
		name     string
		inv      inventory.Inventory
		unmapped []string
	}{
		{
			name: "network",
			inv:  networkInventory(),
			// The modules do not take these values as inputs.
			// The report names each one so that the user can see the gap.
			unmapped: []string{
				"ingress_1_from_port",
				"ingress_1_protocol",
				"ingress_1_source",
				"ingress_1_to_port",
				"flow_log_1_id",
				"flow_log_1_traffic_type",
			},
		},
		{name: "bucket", inv: bucketInventory()},
		{
			name: "role",
			inv:  roleInventory(),
			unmapped: []string{
				"attached_policy_1_document",
				"attached_policy_1_name",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			report, err := generate.Write(dir, test.inv, catalog.Public())
			if err != nil {
				t.Fatalf("write: %v", err)
			}
			other := t.TempDir()
			again, err := generate.Write(other, test.inv, catalog.Public())
			if err != nil {
				t.Fatalf("write again: %v", err)
			}
			if !reflect.DeepEqual(report, again) {
				t.Fatalf("report = %#v, again %#v", report, again)
			}
			if treeText(t, dir) != treeText(t, other) {
				t.Fatal("a second write changed the output")
			}
			compareGolden(t, dir, filepath.Join("testdata", "golden", test.name))
			assertNoModuleCode(t, dir)
			assertNoSecretText(t, dir)
			var gotNames []string
			for _, item := range report.Unmapped {
				if item.Reason != "numbered attribute" {
					t.Fatalf("unmapped %#v", item)
				}
				gotNames = append(gotNames, item.Name)
			}
			if !reflect.DeepEqual(gotNames, test.unmapped) {
				t.Fatalf("unmapped = %#v, want %#v", gotNames, test.unmapped)
			}
		})
	}
}

func TestGoldenNetworkIsAStack(t *testing.T) {
	dir := t.TempDir()
	report, err := generate.Write(dir, networkInventory(), catalog.Public())
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if !reflect.DeepEqual(report.Stacks, []string{"stack-vpc-vpc-0abc1111"}) {
		t.Fatalf("stacks = %#v", report.Stacks)
	}
	if !reflect.DeepEqual(report.Roots, report.Stacks) || len(report.Files) != 5 {
		t.Fatalf("report = %#v", report)
	}
	vpc := readOut(t, dir, "stack-vpc-vpc-0abc1111/vpc-vpc-0abc1111.tf")
	if !strings.Contains(vpc, "git::https://github.com/terraform-aws-modules/terraform-aws-vpc.git?ref=v6.9.0") {
		t.Fatalf("vpc source:\n%s", vpc)
	}
	if !strings.Contains(vpc, "to = module.vpc-vpc-0abc1111.aws_vpc.this[0]") || !strings.Contains(vpc, `id = "vpc-0abc1111"`) {
		t.Fatalf("vpc import:\n%s", vpc)
	}
	if strings.Contains(vpc, "res"+"ource ") {
		t.Fatalf("vpc unit contains a resource block:\n%s", vpc)
	}
	subnet := readOut(t, dir, "stack-vpc-vpc-0abc1111/subnet-subnet-0abc2222.tf")
	if strings.Contains(subnet, "git::") || !strings.Contains(subnet, "aws_subnet") || !strings.Contains(subnet, `id = "subnet-0abc2222"`) {
		t.Fatalf("subnet unit:\n%s", subnet)
	}
	group := readOut(t, dir, "stack-vpc-vpc-0abc1111/security_group-sg-0abc3333.tf")
	if !hasAssign(group, "use_name_prefix", "false") || !strings.Contains(group, "vpc-0abc1111") {
		t.Fatalf("security group unit:\n%s", group)
	}
	if !strings.Contains(group, "?ref=v6.0.0") {
		t.Fatalf("security group source:\n%s", group)
	}
}

func TestRefusesToOverwrite(t *testing.T) {
	dir := t.TempDir()
	inv := inventory.Inventory{Resources: []inventory.Resource{bucketResource(), roleResource()}}
	// iam_role-app sorts before s3_bucket-logs.
	// The existing file is the first file Write opens.
	kept := filepath.Join(dir, "iam_role-app", "main.tf")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := generate.Write(dir, inv, catalog.Public())
	if !errors.Is(err, generate.ErrExists) {
		t.Fatalf("error = %v, want %v", err, generate.ErrExists)
	}
	if !strings.Contains(err.Error(), kept) {
		t.Fatalf("error %q does not contain %s", err, kept)
	}
	text, err := os.ReadFile(kept)
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != "keep\n" {
		t.Fatalf("existing file = %q", text)
	}
	bucketPath := filepath.Join(dir, "s3_bucket-logs", "main.tf")
	if _, statErr := os.Stat(bucketPath); !os.IsNotExist(statErr) {
		t.Fatalf("bucket file stat = %v", statErr)
	}
}

func TestSecondWriteRefuses(t *testing.T) {
	dir := t.TempDir()
	if _, err := generate.Write(dir, bucketInventory(), catalog.Public()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "s3_bucket-logs", "main.tf")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = generate.Write(dir, bucketInventory(), catalog.Public())
	if !errors.Is(err, generate.ErrExists) {
		t.Fatalf("error = %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("the second write changed the file")
	}
}

func TestWriteRejectsBadCall(t *testing.T) {
	inv := bucketInventory()
	_, err := generate.Write("  ", inv, catalog.Public())
	if !errors.Is(err, generate.ErrEmptyDir) {
		t.Fatalf("empty path error = %v", err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = generate.Write(file, inv, catalog.Public())
	if !errors.Is(err, generate.ErrNotDirectory) {
		t.Fatalf("file path error = %v", err)
	}
	_, err = generate.Write(filepath.Join(file, "child"), inv, catalog.Public())
	if err == nil || errors.Is(err, generate.ErrNotDirectory) || errors.Is(err, generate.ErrEmptyDir) {
		t.Fatalf("nested file error = %v", err)
	}
	_, err = generate.Write(t.TempDir(), inv, catalog.Mapping{})
	if !errors.Is(err, catalog.ErrNoName) {
		t.Fatalf("catalog error = %v", err)
	}
	bad := []inventory.Resource{
		{ID: "logs", Managed: inventory.StatusUnmanaged},
		{Type: s3.TypeBucket, Managed: inventory.StatusUnmanaged},
		{Type: s3.TypeBucket, ID: "logs", Managed: "nope"},
	}
	for _, res := range bad {
		dir := filepath.Join(t.TempDir(), "out")
		_, err = generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
		if !errors.Is(err, generate.ErrResource) {
			t.Fatalf("resource %#v error = %v", res, err)
		}
		if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
			t.Fatalf("bad resource created %s", dir)
		}
	}
}

func TestWriteFileErrors(t *testing.T) {
	inv := bucketInventory()
	dir := t.TempDir()
	blocker := filepath.Join(dir, "s3_bucket-logs")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := generate.Write(dir, inv, catalog.Public())
	if err == nil || errors.Is(err, generate.ErrExists) {
		t.Fatalf("blocker error = %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(parent, 0o755)
	})
	_, err = generate.Write(filepath.Join(parent, "out"), inv, catalog.Public())
	if err == nil {
		t.Fatal("write into a read-only parent succeeded")
	}
	unit := t.TempDir()
	leaf := filepath.Join(unit, "s3_bucket-logs")
	if err := os.Mkdir(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leaf, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(leaf, 0o755)
	})
	_, err = generate.Write(unit, inv, catalog.Public())
	if err == nil {
		t.Fatal("write into a read-only unit directory succeeded")
	}
}

func TestSkipsResourcesThatAreNotGenerated(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(network.TypeVPC, "vpc-managed", inventory.StatusManaged, nil, nil),
		resource(network.TypeSubnet, "subnet-unknown", inventory.StatusUnknown, nil, nil),
		resource("aws_kms_key", "key-1", inventory.StatusUnmanaged, nil, nil),
		resource(network.TypeVPC, "vpc-grunt", inventory.StatusUnmanaged, nil, nil),
	}}
	dir := filepath.Join(t.TempDir(), "out")
	report, err := generate.Write(dir, inv, catalog.Gruntwork())
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(report.Files) != 0 || len(report.Stacks) != 0 {
		t.Fatalf("report = %#v", report)
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatal("skip created a directory")
	}
	want := []generate.Item{
		{Type: "aws_kms_key", ID: "key-1", Reason: "catalog has no entry"},
		{Type: network.TypeSubnet, ID: "subnet-unknown", Reason: "resource is unknown"},
		{Type: network.TypeVPC, ID: "vpc-grunt", Reason: "entry has no resource address"},
		{Type: network.TypeVPC, ID: "vpc-managed", Reason: "resource is managed"},
	}
	if !reflect.DeepEqual(report.Skipped, want) {
		t.Fatalf("skipped = %#v, want %#v", report.Skipped, want)
	}
}

func TestManagedTargetStaysOutOfTheStack(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(network.TypeVPC, "vpc-1", inventory.StatusManaged, nil, nil),
		resource(network.TypeSubnet, "subnet-1", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation:   network.RelationMemberOf,
			TargetType: network.TypeVPC,
			TargetID:   "vpc-1",
		}}),
	}}
	dir := t.TempDir()
	report, err := generate.Write(dir, inv, catalog.Public())
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(report.Stacks) != 0 || len(report.Roots) != 1 {
		t.Fatalf("report = %#v", report)
	}
	if report.Roots[0] != "subnet-subnet-1" {
		t.Fatalf("root = %s", report.Roots[0])
	}
}

func TestGroupsUsesWithoutMemberOf(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(network.TypeNATGateway, "nat-1", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation:   network.RelationUses,
			TargetType: network.TypeSubnet,
			TargetID:   "subnet-1",
		}}),
		resource(network.TypeSubnet, "subnet-1", inventory.StatusUnmanaged, nil, nil),
	}}
	report := writeOK(t, inv, catalog.Public())
	if !reflect.DeepEqual(report.Stacks, []string{"stack-nat_gateway-nat-1"}) {
		t.Fatalf("stacks = %#v", report.Stacks)
	}
}

func TestStackRootIsTheSmallestMemberTarget(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(network.TypeVPC, "vpc-m", inventory.StatusUnmanaged, nil, nil),
		resource(network.TypeVPC, "vpc-a", inventory.StatusUnmanaged, nil, nil),
		resource(network.TypeSubnet, "subnet-1", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-m",
		}}),
		resource(network.TypeSecurityGroup, "sg-1", inventory.StatusUnmanaged, map[string]string{"group_name": "web"}, []inventory.Link{{
			Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-a",
		}}),
		resource(network.TypeRouteTable, "rtb-1", inventory.StatusUnmanaged, nil, []inventory.Link{
			{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-a"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-1"},
		}),
	}}
	report := writeOK(t, inv, catalog.Public())
	if !reflect.DeepEqual(report.Stacks, []string{"stack-vpc-vpc-a"}) {
		t.Fatalf("stacks = %#v", report.Stacks)
	}
}

func TestSeparatePairsMakeTwoStacks(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(network.TypeVPC, "vpc-b", inventory.StatusUnmanaged, map[string]string{"cidr_block": "10.2.0.0/16"}, nil),
		resource(network.TypeSubnet, "subnet-b", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-b",
		}}),
		resource(network.TypeVPC, "vpc-a", inventory.StatusUnmanaged, map[string]string{"cidr_block": "10.1.0.0/16"}, nil),
		resource(network.TypeSubnet, "subnet-a", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-a",
		}}),
	}}
	report := writeOK(t, inv, catalog.Public())
	want := []string{"stack-vpc-vpc-a", "stack-vpc-vpc-b"}
	if !reflect.DeepEqual(report.Stacks, want) {
		t.Fatalf("stacks = %#v", report.Stacks)
	}
}

func TestNameCollisionAndSanitize(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(s3.TypeBucket, "a/b", inventory.StatusUnmanaged, nil, nil),
		resource(s3.TypeBucket, "a-b", inventory.StatusUnmanaged, nil, nil),
		resource(s3.TypeBucket, "///", inventory.StatusUnmanaged, nil, nil),
		resource(s3.TypeBucket, "A//B", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation: "notes", TargetType: s3.TypeBucket, TargetID: "a-b",
		}}),
		resource(s3.TypeBucket, "self", inventory.StatusUnmanaged, nil, []inventory.Link{{
			Relation: network.RelationMemberOf, TargetType: s3.TypeBucket, TargetID: "self",
		}}),
	}}
	report := writeOK(t, inv, catalog.Public())
	if len(report.Stacks) != 0 {
		t.Fatalf("stacks = %#v", report.Stacks)
	}
	// IDs sort as ///, A//B, a-b, a/b, self.
	// A//B, a-b, and a/b share one sanitized base.
	// The suffix follows that ID order.
	want := []string{
		"s3_bucket-a-b",
		"s3_bucket-a-b-2",
		"s3_bucket-a-b-3",
		"s3_bucket-resource",
		"s3_bucket-self",
	}
	if !reflect.DeepEqual(report.Roots, want) {
		t.Fatalf("roots = %#v, want %#v", report.Roots, want)
	}
}

func TestTypedConversion(t *testing.T) {
	dir := t.TempDir()
	inv := inventory.Inventory{Resources: []inventory.Resource{
		ecsService("web/api", "ENABLED", "2"),
		albResource("web", "internet-facing"),
		albResource("internal-web", "internal"),
		rdsResource(),
		dbSubnetResource(),
	}}
	// Two load balancers are not linked, so each is a unit.
	// The service, the instance, and the subnet group are units too.
	report, err := generate.Write(dir, inv, catalog.Public())
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	service := readOut(t, dir, "ecs_service-web-api/main.tf")
	for _, needle := range []string{
		`= "api"`,
		"desired_count",
		"= 2",
		"assign_public_ip",
		"= true",
		`["sg-01", "sg-1", "sg-2"]`,
		`["subnet-a", "subnet-b"]`,
		"?ref=v7.7.0",
	} {
		if !strings.Contains(service, needle) {
			t.Fatalf("service missing %s\n%s", needle, service)
		}
	}
	if strings.Contains(service, "security_group_count") || strings.Contains(service, "target_group_1") || strings.Contains(service, "subnet-z") {
		t.Fatalf("service contains an unmapped value\n%s", service)
	}
	var names []string
	for _, item := range report.Unmapped {
		if item.ID == "web/api" {
			names = append(names, item.Name)
		}
	}
	wantUnmapped := []string{"security_group_0", "security_group_" + strings.Repeat("9", 40), "target_group_1"}
	if !reflect.DeepEqual(names, wantUnmapped) {
		t.Fatalf("service unmapped = %#v", names)
	}
	facing := readOut(t, dir, "lb-web/main.tf")
	if !strings.Contains(facing, "internal") || !strings.Contains(facing, "= false") || !strings.Contains(facing, `["sg-8", "sg-9"]`) {
		t.Fatalf("load balancer:\n%s", facing)
	}
	internal := readOut(t, dir, "lb-internal-web/main.tf")
	if !strings.Contains(internal, "internal") || !strings.Contains(internal, "= true") {
		t.Fatalf("internal load balancer:\n%s", internal)
	}
	db := readOut(t, dir, "db_instance-db-1/main.tf")
	for _, needle := range []string{
		"allocated_storage",
		"= 20",
		"backup_retention_period",
		"= 0",
		"deletion_protection",
		"= false",
		"multi_az",
		"= true",
		"publicly_accessible",
		"storage_encrypted",
		`["sg-b", "sg-a"]`,
	} {
		if !strings.Contains(db, needle) {
			t.Fatalf("db missing %s\n%s", needle, db)
		}
	}
	// manage_master_user_password is a flag, not a secret.
	// A secret input name starts the line.
	for _, line := range strings.Split(db, "\n") {
		field := strings.TrimSpace(line)
		if strings.HasPrefix(field, "password") || strings.HasPrefix(field, "master_password") {
			t.Fatalf("db unit contains a password input\n%s", db)
		}
	}
	if !hasAssign(db, "manage_master_user_password", "false") {
		t.Fatalf("db unit does not turn off the managed password input\n%s", db)
	}
	group := readOut(t, dir, "db_subnet_group-db-subnets/main.tf")
	if !hasAssign(group, "name", `"db-subnets"`) || !strings.Contains(group, `["subnet-a", "subnet-b"]`) {
		t.Fatalf("db subnet group:\n%s", group)
	}
}

func TestConversionFailures(t *testing.T) {
	tests := []struct {
		name   string
		res    inventory.Resource
		reason string
	}{
		{name: "bool", res: bucketWith("block_public_acls", "yes"), reason: "not true or false"},
		{name: "redacted bool", res: bucketWith("block_public_acls", inventory.Redacted), reason: "the value is redacted"},
		{name: "number", res: serviceWith("desired_count", "08"), reason: "not a whole number"},
		{name: "negative", res: serviceWith("desired_count", "-1"), reason: "not a whole number"},
		{name: "decimal", res: serviceWith("desired_count", "2.0"), reason: "not a whole number"},
		{name: "scheme", res: albResource("web", "public"), reason: "not internal or internet-facing"},
		{name: "scheme case", res: albResource("web", "Internal"), reason: "not internal or internet-facing"},
		{name: "enabled", res: serviceWith("assign_public_ip", "enabled"), reason: "not ENABLED or DISABLED"},
		{name: "service id", res: ecsService("web", "DISABLED", "1"), reason: "no name suffix"},
		{name: "slash prefix", res: ecsService("/web", "DISABLED", "1"), reason: "no name suffix"},
		{name: "slash suffix", res: ecsService("web/", "DISABLED", "1"), reason: "no name suffix"},
		{name: "versioning", res: bucketWith("versioning", "Custom"), reason: "not Enabled or Suspended"},
		{name: "redacted versioning", res: bucketWith("versioning", inventory.Redacted), reason: "the value is redacted"},
		{name: "trust", res: roleWith("trust_policy", "not-json"), reason: "not a JSON object"},
		{name: "trust array", res: roleWith("trust_policy", "[]"), reason: "not a JSON object"},
		{name: "trust bool", res: roleWith("trust_policy", "true"), reason: "not a JSON object"},
		{name: "trust trailing", res: roleWith("trust_policy", `{"Version":"2012-10-17"} true`), reason: "not a JSON object"},
		{name: "many links", res: securityGroupWithLinks("sg-1", "vpc-1", "vpc-2"), reason: "more than one target"},
		{name: "redacted index", res: serviceWith("security_group_1", inventory.Redacted), reason: "the value is redacted"},
		{name: "redacted link list", res: linkListRedacted(), reason: "the value is redacted"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "out")
			_, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{test.res}}, catalog.Public())
			if !errors.Is(err, generate.ErrConvert) {
				t.Fatalf("error = %v", err)
			}
			if !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("error = %v, want %s", err, test.reason)
			}
			if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
				t.Fatal("a failed conversion created a directory")
			}
		})
	}
}

func TestSuspendedVersioningAndDisabledFlag(t *testing.T) {
	bucket := bucketResource()
	bucket.Attributes["versioning"] = "Suspended"
	bucket.Attributes["block_public_acls"] = "false"
	service := ecsService("cluster/web", "DISABLED", "0")
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{bucket, service}}, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	gotBucket := readOut(t, dir, "s3_bucket-logs/main.tf")
	if !hasAssign(gotBucket, "versioning", `{ mfa_delete = "Disabled", status = "Suspended" }`) || !hasAssign(gotBucket, "block_public_acls", "false") {
		t.Fatalf("bucket:\n%s", gotBucket)
	}
	gotService := readOut(t, dir, "ecs_service-cluster-web/main.tf")
	if !strings.Contains(gotService, "= false") || !strings.Contains(gotService, "= 0") || !strings.Contains(gotService, `= "web"`) {
		t.Fatalf("service:\n%s", gotService)
	}
	if strings.Contains(gotService, "web/api") {
		t.Fatal("service id leaked into the name")
	}
}

func TestNestedServiceName(t *testing.T) {
	dir := t.TempDir()
	res := ecsService("a/b/c", "DISABLED", "1")
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "ecs_service-a-b-c/main.tf")
	if !strings.Contains(text, `= "c"`) {
		t.Fatalf("service:\n%s", text)
	}
}

func TestSecretsUsePlaceholders(t *testing.T) {
	secretValue := "hunter2"
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			s3.TypeBucket: {
				Source:  "https://example.com/bucket.git",
				Version: "v1.2.3",
				Address: "aws_s3_bucket.this[0]",
				Inputs: []catalog.Input{
					{From: "attribute:token", To: "password", Type: catalog.TypeString},
					{From: "attribute:note", To: "note", Type: catalog.TypeString},
					{From: "tags", To: "labels", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
					{From: "index:security_group", To: "secret", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
					{From: "attribute:doc", To: "secret_string", Type: catalog.TypeList, Convert: catalog.ConvertJSONList},
					{From: "id", To: "private_key", Type: catalog.TypeString, Convert: catalog.ConvertECSName},
					{From: "link:member_of:aws_vpc", To: "master_password", Type: catalog.TypeString},
				},
			},
		},
	}
	res := bucketResource()
	res.ID = "cluster/logs"
	res.Attributes = map[string]string{
		"token":            secretValue,
		"note":             inventory.Redacted,
		"security_group_1": secretValue,
		"doc":              inventory.Redacted,
	}
	res.Tags = map[string]string{"Name": inventory.Redacted, "Team": "swale"}
	res.Links = []inventory.Link{{
		Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: inventory.Redacted,
	}}
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "s3_bucket-cluster-logs/main.tf")
	if strings.Contains(text, secretValue) || strings.Contains(text, inventory.Redacted) {
		t.Fatalf("secret text leaked\n%s", text)
	}
	for _, needle := range []string{
		"This input is a secret.",
		"The inventory redacts this value.",
		`password = "replace-me"`,
		`note = "replace-me"`,
		`Name = "replace-me"`,
		`Team = "swale"`,
		`secret = ["replace-me"]`,
		`secret_string = ["replace-me"]`,
		`private_key = "replace-me"`,
		`master_password = "replace-me"`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %s\n%s", needle, text)
		}
	}
}

func TestSecretBoolIsRefused(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			s3.TypeBucket: {
				Source:  "https://example.com/bucket.git",
				Version: "v1.2.3",
				Address: "aws_s3_bucket.this[0]",
				Inputs: []catalog.Input{
					{From: "attribute:flag", To: "password", Type: catalog.TypeBool, Convert: catalog.ConvertBool},
				},
			},
		},
	}
	res := bucketWith("flag", "true")
	_, err := generate.Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{res}}, mapping)
	if !errors.Is(err, generate.ErrConvert) || !strings.Contains(err.Error(), "must be a string") {
		t.Fatalf("error = %v", err)
	}
	res.Attributes["flag"] = inventory.Redacted
	_, err = generate.Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{res}}, mapping)
	if !errors.Is(err, generate.ErrConvert) || !strings.Contains(err.Error(), "the value is redacted") {
		t.Fatalf("redacted error = %v", err)
	}
}

func TestQuotedTextAndGitSource(t *testing.T) {
	value := "say \"hi\"\n${a}%{b}\\\r\t\x01$%"
	res := bucketResource()
	res.Tags = map[string]string{"Name": "logs", "cost-center": value, "1bad": "x"}
	res.Attributes = map[string]string{"versioning": ""}
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			s3.TypeBucket: {
				Source:  "git::git@example.com:team/bucket.git",
				Version: "v1.2.3",
				Address: "aws_s3_bucket.this[0]",
				Inputs: []catalog.Input{
					{From: "id", To: "bucket", Type: catalog.TypeString},
					{From: "arn", To: "bucket_arn", Type: catalog.TypeString},
					{From: "account", To: "account_id", Type: catalog.TypeString},
					{From: "region", To: "region", Type: catalog.TypeString},
					{From: "attribute:versioning", To: "versioning", Type: catalog.TypeMap, Convert: catalog.ConvertS3Versioning},
					{From: "tags", To: "tags", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
				},
			},
		},
	}
	res.ARN = ""
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "s3_bucket-logs/main.tf")
	if !strings.Contains(text, "git::git@example.com:team/bucket.git?ref=v1.2.3") {
		t.Fatalf("source:\n%s", text)
	}
	if strings.Contains(text, "git::git::") || strings.Contains(text, "versioning") || strings.Contains(text, "bucket_arn") {
		t.Fatalf("omitted input was written\n%s", text)
	}
	for _, needle := range []string{`\"hi\"`, `\n`, `$${a}`, `%%{b}`, `\\`, `\r`, `\t`, `\u0001`, `"cost-center"`, `"1bad"`} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %s\n%s", needle, text)
		}
	}
	res.ARN = "arn:aws:s3:::logs"
	res.Account = "111122223333"
	res.Region = "us-east-1"
	dir = t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping); err != nil {
		t.Fatal(err)
	}
	text = readOut(t, dir, "s3_bucket-logs/main.tf")
	if !strings.Contains(text, `bucket_arn = "arn:aws:s3:::logs"`) || !strings.Contains(text, `account_id = "111122223333"`) || !strings.Contains(text, `"us-east-1"`) {
		t.Fatalf("identity inputs:\n%s", text)
	}
}

func TestIndexSuffixList(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			iam.TypeRole: {
				Source:  "https://example.com/iam.git",
				Version: "v1.2.3",
				Address: "aws_iam_role.this[0]",
				Inputs: []catalog.Input{
					{From: "index:attached_policy:arn", To: "policy_arns", Type: catalog.TypeList, Convert: catalog.ConvertIndexList},
				},
			},
		},
	}
	res := roleResource()
	res.Attributes = map[string]string{
		"attached_policy_2_arn":  "arn:aws:iam::111122223333:policy/b",
		"attached_policy_1_arn":  "arn:aws:iam::111122223333:policy/a",
		"attached_policy_1_name": "a",
	}
	dir := t.TempDir()
	report, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping)
	if err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "iam_role-app/main.tf")
	if !strings.Contains(text, `policy_arns = ["arn:aws:iam::111122223333:policy/a", "arn:aws:iam::111122223333:policy/b"]`) {
		t.Fatalf("policies:\n%s", text)
	}
	if strings.Contains(text, "attached_policy_1_name") {
		t.Fatalf("name was written\n%s", text)
	}
	if len(report.Unmapped) != 1 || report.Unmapped[0].Name != "attached_policy_1_name" {
		t.Fatalf("unmapped = %#v", report.Unmapped)
	}
}

func TestRawAddressWithIndex(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			network.TypeSubnet: {Address: "aws_subnet.this[0]", Reason: "one subnet"},
		},
	}
	dir := t.TempDir()
	res := resource(network.TypeSubnet, "subnet-1", inventory.StatusUnmanaged, nil, nil)
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "subnet-subnet-1/main.tf")
	if !strings.Contains(text, "to = aws_subnet.subnet-subnet-1[0]") || strings.Contains(text, "git::") {
		t.Fatalf("raw unit:\n%s", text)
	}
}

func TestEveryPublicEntry(t *testing.T) {
	mapping := catalog.Public()
	var resources []inventory.Resource
	for resourceType, entry := range mapping.Entries {
		id := "item"
		if resourceType == ecs.TypeService {
			id = "cluster/item"
		}
		res := resource(resourceType, id, inventory.StatusUnmanaged, nil, nil)
		switch resourceType {
		case alb.TypeLoadBalancer:
			res.ARN = "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/item/aabbccddeeff0011"
		case alb.TypeTargetGroup:
			res.ARN = "arn:aws:elasticloadbalancing:us-east-1:111122223333:targetgroup/item/aabbccddeeff0011"
		case ecs.TypeTaskDefinition:
			res.ARN = "arn:aws:ecs:us-east-1:111122223333:task-definition/item:1"
		}
		resources = append(resources, res)
		dir := t.TempDir()
		report, err := generate.Write(dir, inventory.Inventory{Resources: resources[len(resources)-1:]}, mapping)
		if err != nil {
			t.Fatalf("%s: %v", resourceType, err)
		}
		if len(report.Files) != 2 {
			t.Fatalf("%s files = %#v", resourceType, report.Files)
		}
		text := readOut(t, dir, report.Files[0])
		if entry.Source == "" {
			if strings.Contains(text, "git::") || !strings.Contains(text, "to = "+resourceType+".") {
				t.Fatalf("%s raw unit:\n%s", resourceType, text)
			}
			continue
		}
		source := "git::" + entry.Source + "?ref=" + entry.Version
		if strings.HasPrefix(entry.Source, "git::") {
			source = entry.Source + "?ref=" + entry.Version
		}
		if !strings.Contains(text, source) || strings.Contains(text, "res"+"ource ") {
			t.Fatalf("%s module unit:\n%s", resourceType, text)
		}
	}
}

func TestSecretTagsAndSecretLinkList(t *testing.T) {
	mapping := catalog.Mapping{
		Name: "user",
		Entries: map[string]catalog.Entry{
			network.TypeSubnet: {
				Source:  "https://example.com/net.git",
				Version: "v1.2.3",
				Address: "aws_subnet.this[0]",
				Inputs: []catalog.Input{
					{From: "tags", To: "password", Type: catalog.TypeMap, Convert: catalog.ConvertStringMap},
					{From: "link:member_of:aws_vpc", To: "secret", Type: catalog.TypeList, Convert: catalog.ConvertLinkList},
				},
			},
		},
	}
	res := resource(network.TypeSubnet, "subnet-1", inventory.StatusUnmanaged, nil, []inventory.Link{{
		Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-secret",
	}})
	res.Tags = map[string]string{"Name": "hidden-name"}
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "subnet-subnet-1/main.tf")
	if strings.Contains(text, "hidden-name") || strings.Contains(text, "vpc-secret") {
		t.Fatalf("secret value leaked\n%s", text)
	}
	if !strings.Contains(text, "This input is a secret.") || !strings.Contains(text, `["replace-me"]`) {
		t.Fatalf("placeholder missing\n%s", text)
	}
}

func TestDuplicateSkippedResourcesSortByReason(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{
		resource(network.TypeVPC, "vpc-1", inventory.StatusManaged, nil, nil),
		resource(network.TypeVPC, "vpc-1", inventory.StatusUnknown, nil, nil),
	}}
	report := writeOK(t, inv, catalog.Public())
	if len(report.Skipped) != 2 || report.Skipped[0].Reason == report.Skipped[1].Reason {
		t.Fatalf("skipped = %#v", report.Skipped)
	}
}

func TestImportIDUsesARN(t *testing.T) {
	tests := []struct {
		typ string
		id  string
		arn string
		rel string
	}{
		{
			typ: alb.TypeLoadBalancer,
			id:  "web",
			arn: "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/web/50dc6c495c0c9188",
			rel: "lb-web/main.tf",
		},
		{
			typ: alb.TypeTargetGroup,
			id:  "web",
			arn: "arn:aws:elasticloadbalancing:us-east-1:111122223333:targetgroup/web/50dc6c495c0c9188",
			rel: "lb_target_group-web/main.tf",
		},
		{
			typ: ecs.TypeTaskDefinition,
			id:  "web:2",
			arn: "arn:aws:ecs:us-east-1:111122223333:task-definition/web:2",
			rel: "ecs_task_definition-web-2/main.tf",
		},
	}
	for _, test := range tests {
		t.Run(test.typ, func(t *testing.T) {
			res := resource(test.typ, test.id, inventory.StatusUnmanaged, nil, nil)
			res.ARN = test.arn
			dir := t.TempDir()
			if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public()); err != nil {
				t.Fatal(err)
			}
			text := readOut(t, dir, test.rel)
			if !strings.Contains(text, `id = "`+test.arn+`"`) {
				t.Fatalf("import id is not the ARN\n%s", text)
			}
			if strings.Contains(text, `id = "`+test.id+`"`) {
				t.Fatalf("import id is the resource id\n%s", text)
			}
		})
	}
}

func TestImportIDRefusesEmptyARN(t *testing.T) {
	types := []struct {
		typ string
		id  string
	}{
		{typ: alb.TypeLoadBalancer, id: "web"},
		{typ: alb.TypeTargetGroup, id: "web"},
		{typ: ecs.TypeTaskDefinition, id: "web:2"},
	}
	for _, test := range types {
		t.Run(test.typ, func(t *testing.T) {
			res := resource(test.typ, test.id, inventory.StatusUnmanaged, nil, nil)
			res.ARN = "  "
			dir := filepath.Join(t.TempDir(), "out")
			_, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
			if !errors.Is(err, generate.ErrNoARN) {
				t.Fatalf("error = %v", err)
			}
			if !strings.Contains(err.Error(), test.typ) || !strings.Contains(err.Error(), test.id) {
				t.Fatalf("error = %v", err)
			}
			if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
				t.Fatal("an empty ARN created a directory")
			}
		})
	}
}

func TestListenerImportIDStaysTheResourceID(t *testing.T) {
	listenerARN := "arn:aws:elasticloadbalancing:us-east-1:111122223333:listener/app/web/50dc6c495c0c9188/aabbccddeeff0011"
	res := resource(alb.TypeListener, listenerARN, inventory.StatusUnmanaged, nil, nil)
	res.ARN = "arn:aws:elasticloadbalancing:us-east-1:111122223333:listener/app/web/50dc6c495c0c9188/ffffeeeeddddcccc"
	dir := t.TempDir()
	report, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Files) != 2 {
		t.Fatalf("files = %#v", report.Files)
	}
	text := readOut(t, dir, report.Files[0])
	if !strings.Contains(text, `id = "`+listenerARN+`"`) {
		t.Fatalf("listener import:\n%s", text)
	}
	if strings.Contains(text, res.ARN) {
		t.Fatalf("listener used the ARN field\n%s", text)
	}
}

func TestECSServiceKeepsTheExistingTaskDefinition(t *testing.T) {
	res := ecsService("web/api", "ENABLED", "2")
	res.Account = "111122223333"
	res.Region = "us-east-1"
	res.Attributes["cluster"] = "web"
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "ecs_service-web-api/main.tf")
	for _, name := range []string{
		"create_task_definition",
		"create_task_exec_iam_role",
		"create_task_exec_policy",
		"create_tasks_iam_role",
		"create_security_group",
	} {
		if !hasAssign(text, name, "false") {
			t.Fatalf("missing %s = false\n%s", name, text)
		}
	}
	if !hasAssign(text, "cluster_arn", `"arn:aws:ecs:us-east-1:111122223333:cluster/web"`) {
		t.Fatalf("cluster ARN:\n%s", text)
	}
	if !strings.Contains(text, `["sg-01", "sg-1", "sg-2"]`) {
		t.Fatalf("security groups:\n%s", text)
	}
}

func TestECSClusterARN(t *testing.T) {
	const (
		region  = "us-east-1"
		account = "111122223333"
		built   = "arn:aws:ecs:us-east-1:111122223333:cluster/web"
	)
	base := func() inventory.Resource {
		res := ecsService("web/api", "DISABLED", "1")
		res.Region = region
		res.Account = account
		delete(res.Attributes, "cluster")
		res.Links = nil
		return res
	}
	t.Run("attribute", func(t *testing.T) {
		res := base()
		res.Attributes["cluster"] = "  web  "
		assertCluster(t, res, built)
	})
	t.Run("link name", func(t *testing.T) {
		res := base()
		res.Links = []inventory.Link{
			{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: ""},
			{Relation: "runs_on", TargetType: network.TypeSubnet, TargetID: "subnet-a"},
			{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: "web"},
			{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: "web"},
		}
		assertCluster(t, res, built)
	})
	t.Run("link ARN", func(t *testing.T) {
		res := base()
		res.Region = "eu-west-1"
		res.Account = "444455556666"
		res.Links = []inventory.Link{{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: built}}
		assertCluster(t, res, built)
	})
	t.Run("attribute matches link", func(t *testing.T) {
		res := base()
		res.Attributes["cluster"] = "web"
		res.Links = []inventory.Link{{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: built}}
		assertCluster(t, res, built)
	})
	t.Run("attribute ARN", func(t *testing.T) {
		res := base()
		res.Region = "eu-west-1"
		res.Account = "444455556666"
		res.Attributes["cluster"] = built
		assertCluster(t, res, built)
	})
	failures := []struct {
		name   string
		mutate func(*inventory.Resource)
		reason string
	}{
		{name: "mismatch", mutate: func(res *inventory.Resource) {
			res.Attributes["cluster"] = "web"
			res.Links = []inventory.Link{{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: "other"}}
		}, reason: "does not match"},
		{name: "two links", mutate: func(res *inventory.Resource) {
			res.Links = []inventory.Link{
				{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: "web"},
				{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: "other"},
			}
		}, reason: "more than one target"},
		{name: "bad ARN", mutate: func(res *inventory.Resource) {
			res.Attributes["cluster"] = "arn:aws:s3:::logs"
		}, reason: "cluster ARN is not valid"},
		{name: "bad link", mutate: func(res *inventory.Resource) {
			res.Links = []inventory.Link{{Relation: "runs_on", TargetType: ecs.TypeCluster, TargetID: "arn:aws:s3:::logs"}}
		}, reason: "cluster ARN is not valid"},
		{name: "slash", mutate: func(res *inventory.Resource) {
			res.Attributes["cluster"] = "web/api"
		}, reason: "cluster name is not valid"},
		{name: "no account", mutate: func(res *inventory.Resource) {
			res.Account = ""
			res.Attributes["cluster"] = "web"
		}, reason: "needs a region and an account"},
		{name: "bad region", mutate: func(res *inventory.Resource) {
			res.Region = "us:east"
			res.Attributes["cluster"] = "web"
		}, reason: "needs a region and an account"},
		{name: "bad account", mutate: func(res *inventory.Resource) {
			res.Account = "1111/2222"
			res.Attributes["cluster"] = "web"
		}, reason: "needs a region and an account"},
		{name: "blank", mutate: func(res *inventory.Resource) {
			res.Attributes["cluster"] = "   "
		}, reason: "cluster name is empty"},
		{name: "redacted", mutate: func(res *inventory.Resource) {
			res.Attributes["cluster"] = inventory.Redacted
		}, reason: "the value is redacted"},
	}
	for _, test := range failures {
		t.Run(test.name, func(t *testing.T) {
			res := base()
			test.mutate(&res)
			dir := filepath.Join(t.TempDir(), "out")
			_, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
			if !errors.Is(err, generate.ErrConvert) || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("error = %v", err)
			}
			if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
				t.Fatal("a bad cluster created a directory")
			}
			if strings.Contains(err.Error(), inventory.Redacted) {
				t.Fatalf("error contains the redacted marker: %v", err)
			}
		})
	}
	t.Run("omitted", func(t *testing.T) {
		res := base()
		dir := t.TempDir()
		if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public()); err != nil {
			t.Fatal(err)
		}
		text := readOut(t, dir, "ecs_service-web-api/main.tf")
		if strings.Contains(text, "cluster_arn") {
			t.Fatalf("cluster ARN was written\n%s", text)
		}
	})
}

func assertCluster(t *testing.T, res inventory.Resource, arn string) {
	t.Helper()
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "ecs_service-web-api/main.tf")
	if !hasAssign(text, "cluster_arn", `"`+arn+`"`) {
		t.Fatalf("cluster ARN:\n%s", text)
	}
}

func hasAssign(text, name, value string) bool {
	return strings.Contains(strings.Join(strings.Fields(text), " "), name+" = "+value)
}

func TestEmptyInventory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	report, err := generate.Write(dir, inventory.Inventory{}, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Files) != 0 || len(report.Skipped) != 0 {
		t.Fatalf("report = %#v", report)
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatal("empty inventory created a directory")
	}
}

func TestWriteLeavesInventoryUnchanged(t *testing.T) {
	inv := networkInventory()
	before, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generate.Write(t.TempDir(), inv, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("write changed the inventory")
	}
}

func TestOmittedLinkAndEmptyAttribute(t *testing.T) {
	res := securityGroupWithLinks("sg-1")
	res.Attributes["description"] = ""
	dir := t.TempDir()
	if _, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, "security_group-sg-1/main.tf")
	if strings.Contains(text, "vpc_id") || strings.Contains(text, "description") {
		t.Fatalf("omitted inputs were written\n%s", text)
	}
	if !hasAssign(text, "name", `"web"`) {
		t.Fatalf("name missing\n%s", text)
	}
}

func networkInventory() inventory.Inventory {
	return inventory.Inventory{Resources: []inventory.Resource{
		{
			Type:    network.TypeVPC,
			ID:      "vpc-0abc1111",
			ARN:     "arn:aws:ec2:us-east-1:111122223333:vpc/vpc-0abc1111",
			Account: "111122223333",
			Region:  "us-east-1",
			Managed: inventory.StatusUnmanaged,
			Tags:    map[string]string{"Name": "app"},
			Attributes: map[string]string{
				"cidr_block":              "10.1.0.0/16",
				"instance_tenancy":        "default",
				"enable_dns_hostnames":    "false",
				"enable_dns_support":      "true",
				"flow_log_count":          "1",
				"flow_log_1_id":           "fl-0abc4444",
				"flow_log_1_traffic_type": "REJECT",
			},
		},
		{
			Type:    network.TypeSubnet,
			ID:      "subnet-0abc2222",
			Account: "111122223333",
			Region:  "us-east-1",
			Managed: inventory.StatusUnmanaged,
			Tags:    map[string]string{"Name": "app-a"},
			Links: []inventory.Link{{
				Relation:   network.RelationMemberOf,
				TargetType: network.TypeVPC,
				TargetID:   "vpc-0abc1111",
			}},
		},
		{
			Type:    network.TypeSubnet,
			ID:      "subnet-0abc5555",
			Account: "111122223333",
			Region:  "us-east-1",
			Managed: inventory.StatusUnmanaged,
			Tags:    map[string]string{"Name": "app-b"},
			Links: []inventory.Link{{
				Relation:   network.RelationMemberOf,
				TargetType: network.TypeVPC,
				TargetID:   "vpc-0abc1111",
			}},
		},
		{
			Type:    network.TypeSecurityGroup,
			ID:      "sg-0abc3333",
			Account: "111122223333",
			Region:  "us-east-1",
			Managed: inventory.StatusUnmanaged,
			Tags:    map[string]string{"Name": "web"},
			Attributes: map[string]string{
				"group_name":          "web",
				"description":         "web tier",
				"ingress_rule_count":  "1",
				"ingress_1_protocol":  "tcp",
				"ingress_1_from_port": "443",
				"ingress_1_to_port":   "443",
				"ingress_1_source":    "0.0.0.0/0",
				"egress_rule_count":   "0",
			},
			Links: []inventory.Link{{
				Relation:   network.RelationMemberOf,
				TargetType: network.TypeVPC,
				TargetID:   "vpc-0abc1111",
			}},
		},
	}}
}

func bucketInventory() inventory.Inventory {
	return inventory.Inventory{Resources: []inventory.Resource{bucketResource()}}
}

func bucketResource() inventory.Resource {
	return inventory.Resource{
		Type:    s3.TypeBucket,
		ID:      "logs",
		ARN:     "arn:aws:s3:::logs",
		Account: "111122223333",
		Region:  "us-east-1",
		Managed: inventory.StatusUnmanaged,
		Tags:    map[string]string{"Name": "logs"},
		Attributes: map[string]string{
			"versioning":              "Enabled",
			"public_access_block":     "true",
			"mfa_delete":              "Disabled",
			"bucket_policy":           `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::logs/*"}]}`,
			"block_public_acls":       "true",
			"ignore_public_acls":      "false",
			"block_public_policy":     "true",
			"restrict_public_buckets": "true",
		},
	}
}

func roleInventory() inventory.Inventory {
	return inventory.Inventory{Resources: []inventory.Resource{roleResource()}}
}

func roleResource() inventory.Resource {
	return inventory.Resource{
		Type:    iam.TypeRole,
		ID:      "app",
		ARN:     "arn:aws:iam::111122223333:role/app",
		Account: "111122223333",
		Region:  "us-east-1",
		Managed: inventory.StatusUnmanaged,
		Tags:    map[string]string{"Name": "app"},
		Attributes: map[string]string{
			"path":                       "/",
			"trust_policy":               `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`,
			"attached_policy_count":      "1",
			"attached_policy_1_name":     "app",
			"attached_policy_1_arn":      "arn:aws:iam::111122223333:policy/app",
			"attached_policy_1_document": `{"Version":"2012-10-17"}`,
		},
	}
}

func bucketWith(key, value string) inventory.Resource {
	res := bucketResource()
	res.Attributes[key] = value
	return res
}

func roleWith(key, value string) inventory.Resource {
	res := roleResource()
	res.Attributes[key] = value
	return res
}

func serviceWith(key, value string) inventory.Resource {
	res := ecsService("cluster/web", "DISABLED", "1")
	res.Attributes[key] = value
	return res
}

func ecsService(id, publicIP, count string) inventory.Resource {
	return inventory.Resource{
		Type:    ecs.TypeService,
		ID:      id,
		Account: "111122223333",
		Region:  "us-east-1",
		Managed: inventory.StatusUnmanaged,
		Attributes: map[string]string{
			"launch_type":       "FARGATE",
			"desired_count":     count,
			"assign_public_ip":  publicIP,
			"task_definition":   "web:1",
			"security_group_0":  "sg-0",
			"security_group_01": "sg-01",
			"security_group_1":  "sg-1",
			"security_group_2":  "sg-2",
			"security_group_" + strings.Repeat("9", 40): "sg-big",
			"security_group_count":                      "4",
			"target_group_1":                            "tg-1",
		},
		Links: []inventory.Link{
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: ""},
			{Relation: "other", TargetType: network.TypeSubnet, TargetID: "subnet-z"},
		},
	}
}

func albResource(id, scheme string) inventory.Resource {
	return inventory.Resource{
		Type:    alb.TypeLoadBalancer,
		ID:      id,
		ARN:     "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/" + id + "/50dc6c495c0c9188",
		Account: "111122223333",
		Region:  "us-east-1",
		Managed: inventory.StatusUnmanaged,
		Attributes: map[string]string{
			"scheme":           scheme,
			"ip_address_type":  "ipv4",
			"type":             "application",
			"security_group_2": "sg-9",
			"security_group_1": "sg-8",
		},
		Links: []inventory.Link{
			{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: "vpc-1"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
		},
	}
}

func rdsResource() inventory.Resource {
	return inventory.Resource{
		Type:    rds.TypeDBInstance,
		ID:      "db-1",
		Account: "111122223333",
		Region:  "us-east-1",
		Managed: inventory.StatusUnmanaged,
		Attributes: map[string]string{
			"class":                   "db.t3.micro",
			"engine":                  "postgres",
			"engine_version":          "16.3",
			"master_username":         "app",
			"allocated_storage":       "20",
			"backup_retention_period": "0",
			"publicly_accessible":     "false",
			"storage_encrypted":       "true",
			"multi_az":                "true",
			"deletion_protection":     "false",
			"security_group_1":        "sg-b",
			"security_group_2":        "sg-a",
		},
	}
}

func dbSubnetResource() inventory.Resource {
	return inventory.Resource{
		Type:    rds.TypeDBSubnetGroup,
		ID:      "db-subnets",
		Account: "111122223333",
		Region:  "us-east-1",
		Managed: inventory.StatusUnmanaged,
		Attributes: map[string]string{
			"description": "database",
		},
		Links: []inventory.Link{
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-b"},
			{Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: "subnet-a"},
		},
	}
}

func linkListRedacted() inventory.Resource {
	res := ecsService("cluster/web", "DISABLED", "1")
	res.Links = []inventory.Link{{
		Relation: network.RelationUses, TargetType: network.TypeSubnet, TargetID: inventory.Redacted,
	}}
	return res
}

func securityGroupWithLinks(id string, vpcIDs ...string) inventory.Resource {
	res := resource(network.TypeSecurityGroup, id, inventory.StatusUnmanaged, map[string]string{
		"group_name":  "web",
		"description": "web tier",
	}, nil)
	for _, vpcID := range vpcIDs {
		res.Links = append(res.Links, inventory.Link{
			Relation:   network.RelationMemberOf,
			TargetType: network.TypeVPC,
			TargetID:   vpcID,
		})
	}
	return res
}

func resource(resourceType, id string, status inventory.ManagedStatus, attrs map[string]string, links []inventory.Link) inventory.Resource {
	return inventory.Resource{
		Type:       resourceType,
		ID:         id,
		Account:    "111122223333",
		Region:     "us-east-1",
		Managed:    status,
		Attributes: attrs,
		Links:      links,
	}
}

func writeOK(t *testing.T, inv inventory.Inventory, mapping catalog.Mapping) generate.Report {
	t.Helper()
	report, err := generate.Write(t.TempDir(), inv, mapping)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	return report
}

func readOut(t *testing.T, dir, rel string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(text)
}

func compareGolden(t *testing.T, gotDir, wantDir string) {
	t.Helper()
	got := treeText(t, gotDir)
	if _, err := os.Stat(wantDir); err != nil {
		t.Fatalf("missing golden %s: %v\n--- got ---\n%s", wantDir, err, got)
	}
	want := treeText(t, wantDir)
	if got != want {
		t.Fatalf("golden mismatch for %s\n--- got ---\n%s\n--- want ---\n%s", wantDir, got, want)
	}
}

func treeText(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b.WriteString("## ")
		b.WriteString(filepath.ToSlash(rel))
		b.WriteByte('\n')
		b.Write(text)
		if len(text) == 0 || text[len(text)-1] != '\n' {
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return b.String()
}

// moduleCode matches a block that a module has and a generated root does not have.
var moduleCode = regexp.MustCompile(`(?m)^(?:variable|output|data) "|^locals \{`)

func assertNoModuleCode(t *testing.T, dir string) string {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".tf") {
			t.Errorf("unexpected file %s", path)
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if moduleCode.Match(text) {
			t.Errorf("module source in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ""
}

func assertNoSecretText(t *testing.T, dir string) {
	t.Helper()
	text := treeText(t, dir)
	if strings.Contains(text, inventory.Redacted) {
		t.Fatalf("output contains the redacted marker\n%s", text)
	}
}

func TestImportedUnits(t *testing.T) {
	f, err := os.Open("testdata/imports/inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	inv, err := inventory.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := generate.Write(dir, inv, catalog.Public()); err != nil {
		t.Fatal(err)
	}
	compareGolden(t, dir, "testdata/golden/imports")
}

func TestRetryAfterPartialWrite(t *testing.T) {
	dir := t.TempDir()
	inv := bucketInventory()
	inv.Resources = append(inv.Resources, roleInventory().Resources...)
	conflict := filepath.Join(dir, "s3_bucket-logs", "main.tf")
	if err := os.MkdirAll(filepath.Dir(conflict), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conflict, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := generate.Write(dir, inv, catalog.Public()); !errors.Is(err, generate.ErrExists) {
		t.Fatal(err)
	}
	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	if _, err := generate.Write(dir, inv, catalog.Public()); err != nil {
		t.Fatal(err)
	}
}
