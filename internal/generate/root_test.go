package generate_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/iam"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
)

// memberOf returns the links of a resource in the VPC with the given ID.
func memberOf(vpc string) []inventory.Link {
	return []inventory.Link{{Relation: network.RelationMemberOf, TargetType: network.TypeVPC, TargetID: vpc}}
}

// TestProviderScope checks the account and the Region of the provider block.
func TestProviderScope(t *testing.T) {
	tests := []struct {
		name    string
		typ     string
		arn     string
		account string
		region  string
		want    string
		err     error
	}{
		{name: "regional", typ: s3.TypeBucket, account: "111122223333", region: "eu-west-1", want: "eu-west-1"},
		{name: "global", typ: iam.TypeRole, arn: "arn:aws:iam::111122223333:role/app", account: "111122223333", want: "us-east-1"},
		{name: "global in China", typ: iam.TypeRole, arn: "arn:aws-cn:iam::111122223333:role/app", account: "111122223333", want: "cn-north-1"},
		{name: "global in GovCloud", typ: iam.TypeRole, arn: "arn:aws-us-gov:iam::111122223333:role/app", account: "111122223333", want: "us-gov-west-1"},
		{name: "global with no ARN", typ: iam.TypeRole, account: "111122223333", err: generate.ErrNoRegion},
		{name: "regional with no Region", typ: s3.TypeBucket, arn: "arn:aws:s3:::app", account: "111122223333", err: generate.ErrNoRegion},
		{name: "no account", typ: s3.TypeBucket, region: "eu-west-1", err: generate.ErrNoAccount},
		{name: "bad account", typ: s3.TypeBucket, account: "1234", region: "eu-west-1", err: generate.ErrNoAccount},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			res := inventory.Resource{Type: test.typ, ID: "app", ARN: test.arn, Account: test.account, Region: test.region, Managed: inventory.StatusUnmanaged}
			dir := filepath.Join(t.TempDir(), "out")
			report, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
			if !errors.Is(err, test.err) {
				t.Fatalf("error = %v, want %v", err, test.err)
			}
			if test.err != nil {
				if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
					t.Fatal("a refused resource created a directory")
				}
				return
			}
			text := readOut(t, dir, report.Roots[0]+"/providers.tf")
			if !hasAssign(text, "region", `"`+test.want+`"`) || !hasAssign(text, "allowed_account_ids", `["`+test.account+`"]`) {
				t.Fatalf("providers:\n%s", text)
			}
			if strings.Contains(text, "backend \"") {
				t.Fatalf("a root has a backend block:\n%s", text)
			}
		})
	}
}

// TestRootHasOneAccountAndRegion checks resources that link to an ID that exists in more than one Region.
func TestRootHasOneAccountAndRegion(t *testing.T) {
	var resources []inventory.Resource
	for _, region := range []string{"us-east-1", "eu-west-1"} {
		for _, res := range []inventory.Resource{
			resource(network.TypeVPC, "vpc-1", inventory.StatusUnmanaged, nil, nil),
			resource(network.TypeSubnet, "subnet-1", inventory.StatusUnmanaged, nil, memberOf("vpc-1")),
		} {
			res.Region = region
			resources = append(resources, res)
		}
	}
	other := resource(network.TypeSubnet, "subnet-2", inventory.StatusUnmanaged, nil, memberOf("vpc-1"))
	other.Account = "444455556666"
	twin := resource(s3.TypeBucket, "logs", inventory.StatusUnmanaged, nil, nil)
	twinOther := twin
	twinOther.Account = "444455556666"
	resources = append(resources, other, twinOther, twin)
	dir := t.TempDir()
	report, err := generate.Write(dir, inventory.Inventory{Resources: resources}, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"s3_bucket-logs", "s3_bucket-logs-2", "stack-vpc-vpc-1", "stack-vpc-vpc-1-2", "subnet-subnet-2"}
	if !reflect.DeepEqual(report.Roots, want) {
		t.Fatalf("roots = %v, want %v", report.Roots, want)
	}
	for root, region := range map[string]string{"stack-vpc-vpc-1": "eu-west-1", "stack-vpc-vpc-1-2": "us-east-1"} {
		if text := readOut(t, dir, root+"/providers.tf"); !hasAssign(text, "region", `"`+region+`"`) {
			t.Fatalf("%s:\n%s", root, text)
		}
	}
	if text := readOut(t, dir, "s3_bucket-logs-2/providers.tf"); !strings.Contains(text, "444455556666") {
		t.Fatalf("second bucket:\n%s", text)
	}
}

// TestNamesInOneRoot checks IDs that would give an equal name or an override file.
func TestNamesInOneRoot(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{resource(network.TypeVPC, "vpc-1", inventory.StatusUnmanaged, nil, nil)}}
	for _, id := range []string{"A", "a", "a-2", "b_override"} {
		inv.Resources = append(inv.Resources, resource(network.TypeSubnet, id, inventory.StatusUnmanaged, nil, memberOf("vpc-1")))
	}
	dir := t.TempDir()
	report, err := generate.Write(dir, inv, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, name := range []string{"providers", "subnet-a-2-2", "subnet-a-2", "subnet-a", "subnet-b-override", "vpc-vpc-1"} {
		want = append(want, "stack-vpc-vpc-1/"+name+".tf")
	}
	if !reflect.DeepEqual(report.Files, want) {
		t.Fatalf("files = %v, want %v", report.Files, want)
	}
	for name, id := range map[string]string{"subnet-a": "A", "subnet-a-2": "a", "subnet-a-2-2": "a-2", "subnet-b-override": "b_override"} {
		text := readOut(t, dir, "stack-vpc-vpc-1/"+name+".tf")
		if !strings.Contains(text, `"aws_subnet" "`+name+`" {`) || !strings.Contains(text, "to = aws_subnet."+name+"\n  id = \""+id+"\"") {
			t.Fatalf("%s:\n%s", name, text)
		}
	}
}

// TestRefusesRootWithOtherFile checks a root directory that holds a file that Write does not write.
// Terraform would read that file as a part of the root.
func TestRefusesRootWithOtherFile(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "s3_bucket-logs", "other.tf")
	if err := os.Mkdir(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{bucketResource(), roleResource()}}, catalog.Public())
	if !errors.Is(err, generate.ErrExists) || !strings.Contains(err.Error(), other) {
		t.Fatalf("error = %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
}

// noUnits is a Terragrunt runner for a repository without a Terragrunt unit.
type noUnits struct{}

func (noUnits) Run(context.Context, string, string, ...string) ([]byte, error) {
	return []byte("[]"), nil
}

// TestDiscoverFindsGeneratedRoots checks that Swale finds each generated root.
// A root with no state is an error that names the root.
// A root with local state marks its resources as managed.
func TestDiscoverFindsGeneratedRoots(t *testing.T) {
	dir := t.TempDir()
	inv := networkInventory()
	inv.Resources = append(inv.Resources, bucketResource())
	report, err := generate.Write(dir, inv, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	_, err = managed.Mark(context.Background(), noUnits{}, dir, inv)
	var unread *managed.UnreadError
	if !errors.As(err, &unread) || !reflect.DeepEqual(unread.Roots, report.Roots) {
		t.Fatalf("error = %v, want the roots %v", err, report.Roots)
	}
	for root, state := range map[string]string{
		"s3_bucket-logs":         `{"version":4,"resources":[]}`,
		"stack-vpc-vpc-0abc1111": `{"version":4,"resources":[{"module":"module.vpc-vpc-0abc1111","mode":"managed","type":"aws_vpc","name":"this","instances":[{"index_key":0,"attributes":{"id":"vpc-0abc1111"}}]}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, root, "terraform.tfstate"), []byte(state), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marked, err := managed.Mark(context.Background(), noUnits{}, dir, inv)
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range marked.Resources {
		want := inventory.StatusUnmanaged
		if res.Type == network.TypeVPC {
			want = inventory.StatusManaged
		}
		if res.Managed != want {
			t.Fatalf("%s is %s, want %s", res.ID, res.Managed, want)
		}
	}
}

// TestDuplicateResourceWritesNothing checks an inventory that holds one resource two times.
// The two units have the same path, so the second file stops the write, and Write removes the first files.
func TestDuplicateResourceWritesNothing(t *testing.T) {
	dir := t.TempDir()
	_, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{bucketResource(), bucketResource()}}, catalog.Public())
	if !errors.Is(err, generate.ErrExists) {
		t.Fatalf("error = %v, want %v", err, generate.ErrExists)
	}
	if text := treeText(t, dir); text != "" {
		t.Fatalf("files stay after a refused write:\n%s", text)
	}
}
