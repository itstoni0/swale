package generate_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
)

// bucketChild is one child resource that the s3-bucket module v5.18.0 creates from the unit inputs.
type bucketChild struct {
	address string
	// attribute is the inventory attribute that tells that the child exists.
	attribute string
	value     string
	// toggle is the module input that turns the child on or off.
	// toggle is empty when the presence of the input itself turns the child on.
	toggle string
}

// bucketChildren lists each child that the unit must import when it exists.
// main.tf: aws_s3_bucket_versioning uses count when var.versioning is not empty.
// main.tf: aws_s3_bucket_public_access_block uses count when var.attach_public_policy is true, and the default is true.
// main.tf: aws_s3_bucket_policy uses count when var.attach_policy is true, and the default is false.
var bucketChildren = []bucketChild{
	{address: "aws_s3_bucket_versioning.this[0]", attribute: "versioning", value: "Enabled"},
	{address: "aws_s3_bucket_public_access_block.this[0]", attribute: "public_access_block", value: "true", toggle: "attach_public_policy"},
	{address: "aws_s3_bucket_policy.this[0]", attribute: "bucket_policy", value: `{"Version":"2012-10-17","Statement":[]}`, toggle: "attach_policy"},
}

// importTo matches the address of an import block and captures the address inside the module.
var importTo = regexp.MustCompile(`(?m)^  to = module\.[a-z][a-z0-9_-]*\.(\S+)$`)
var importID = regexp.MustCompile(`(?m)^  id = (\S+)$`)

// TestBucketChildrenImportWhenPresent checks each subset of the child resources.
// A child that exists is imported, and its toggle is true.
// A child that does not exist is not imported, and its toggle is false.
// The test fails when a catalog entry drops a child or a toggle.
func TestBucketChildrenImportWhenPresent(t *testing.T) {
	for mask := 0; mask < 1<<len(bucketChildren); mask++ {
		res := resource(s3.TypeBucket, "demo", inventory.StatusUnmanaged, map[string]string{}, nil)
		var name []string
		for i, child := range bucketChildren {
			if mask&(1<<i) != 0 {
				res.Attributes[child.attribute] = child.value
				name = append(name, child.attribute)
			}
		}
		t.Run("present="+strings.Join(name, "+"), func(t *testing.T) {
			text := writeOne(t, res)
			want := []string{"aws_s3_bucket.this[0]"}
			for i, child := range bucketChildren {
				present := mask&(1<<i) != 0
				if present {
					want = append(want, child.address)
				}
				if child.toggle == "" {
					continue
				}
				value := "false"
				if present {
					value = "true"
				}
				if !hasAssign(text, child.toggle, value) {
					t.Fatalf("unit does not set %s = %s\n%s", child.toggle, value, text)
				}
			}
			var got []string
			for _, match := range importTo.FindAllStringSubmatch(text, -1) {
				got = append(got, match[1])
			}
			if !slices.Equal(got, want) {
				t.Fatalf("imports = %v, want %v\n%s", got, want, text)
			}
			for _, match := range importID.FindAllStringSubmatch(text, -1) {
				if match[1] != `"demo"` {
					t.Fatalf("import id = %s, want the bucket name\n%s", match[1], text)
				}
			}
		})
	}
}

// TestBucketKeepsPublicAccessBlockOnImport checks the constant for skip_destroy_public_access_block.
// The import cannot read skip_destroy, so the module default true plans an update after the import.
func TestBucketKeepsPublicAccessBlockOnImport(t *testing.T) {
	text := writeOne(t, resource(s3.TypeBucket, "demo", inventory.StatusUnmanaged, map[string]string{"public_access_block": "true"}, nil))
	if !hasAssign(text, "skip_destroy_public_access_block", "false") {
		t.Fatalf("unit does not set skip_destroy_public_access_block = false\n%s", text)
	}
}

// TestBucketVersioningMFADelete checks the mfa_delete key in the versioning input.
// The unit gives the discovered value, so the plan shows no MFA delete change.
// The unit leaves out mfa_delete when discovery has no value.
func TestBucketVersioningMFADelete(t *testing.T) {
	tests := []struct {
		name  string
		attrs map[string]string
		want  string
	}{
		{name: "enabled", attrs: map[string]string{"versioning": "Enabled", "mfa_delete": "Enabled"}, want: `versioning = { mfa_delete = "Enabled", status = "Enabled" }`},
		{name: "disabled", attrs: map[string]string{"versioning": "Suspended", "mfa_delete": "Disabled"}, want: `versioning = { mfa_delete = "Disabled", status = "Suspended" }`},
		{name: "no value", attrs: map[string]string{"versioning": "Enabled"}, want: `versioning = { status = "Enabled" }`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			text := writeOne(t, resource(s3.TypeBucket, "demo", inventory.StatusUnmanaged, test.attrs, nil))
			if !strings.Contains(strings.Join(strings.Fields(text), " "), test.want) {
				t.Fatalf("unit does not contain %s\n%s", test.want, text)
			}
		})
	}
}

// TestBucketMFADeleteWithoutVersioning checks an MFA delete status with no versioning status.
// A versioning input with only mfa_delete makes the module create versioning with the status Enabled.
// The unit does not guess the status, so it leaves out the versioning input and the versioning import.
func TestBucketMFADeleteWithoutVersioning(t *testing.T) {
	text := writeOne(t, resource(s3.TypeBucket, "demo", inventory.StatusUnmanaged, map[string]string{"mfa_delete": "Enabled"}, nil))
	if strings.Contains(text, "versioning") {
		t.Fatalf("unit sets versioning with no versioning status\n%s", text)
	}
}

// TestBucketRefusesBadMFADelete checks an MFA delete value that is not Enabled or Disabled.
func TestBucketRefusesBadMFADelete(t *testing.T) {
	for _, value := range []string{"yes", "enabled", inventory.Redacted} {
		res := resource(s3.TypeBucket, "demo", inventory.StatusUnmanaged, map[string]string{"versioning": "Enabled", "mfa_delete": value}, nil)
		_, err := generate.Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{res}}, catalog.Public())
		if !errors.Is(err, generate.ErrConvert) {
			t.Fatalf("mfa_delete %q: err = %v, want ErrConvert", value, err)
		}
	}
}

// TestChildWithNoWhenIsAlwaysImported checks a child that the module always creates.
func TestChildWithNoWhenIsAlwaysImported(t *testing.T) {
	mapping := catalog.Mapping{Name: "user", Entries: map[string]catalog.Entry{
		s3.TypeBucket: {
			Source:   "https://example.com/s3.git",
			Version:  "v1.2.3",
			Address:  "aws_s3_bucket.this[0]",
			Children: []catalog.Child{{Address: "aws_s3_bucket_ownership_controls.this[0]"}},
		},
	}}
	res := resource(s3.TypeBucket, "demo", inventory.StatusUnmanaged, nil, nil)
	dir := t.TempDir()
	report, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping)
	if err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, report.Files[0])
	var got []string
	for _, match := range importTo.FindAllStringSubmatch(text, -1) {
		got = append(got, match[1])
	}
	if want := []string{"aws_s3_bucket.this[0]", "aws_s3_bucket_ownership_controls.this[0]"}; !slices.Equal(got, want) {
		t.Fatalf("imports = %v, want %v\n%s", got, want, text)
	}
}

// TestChildImportsUseParentID checks a child import for a resource that imports by ARN.
func TestChildImportsUseParentID(t *testing.T) {
	mapping := catalog.Mapping{Name: "user", Entries: map[string]catalog.Entry{
		"aws_lb": {
			Source:   "https://example.com/alb.git",
			Version:  "v1.2.3",
			Address:  "aws_lb.this[0]",
			Children: []catalog.Child{{Address: "aws_lb_listener.this[0]", When: "attribute:listener", Switch: "create_listener"}},
		},
	}}
	res := resource("aws_lb", "demo", inventory.StatusUnmanaged, map[string]string{"listener": "yes"}, nil)
	res.ARN = "arn:aws:elasticloadbalancing:us-east-1:111122223333:loadbalancer/app/demo/abc"
	dir := t.TempDir()
	report, err := generate.Write(dir, inventory.Inventory{Resources: []inventory.Resource{res}}, mapping)
	if err != nil {
		t.Fatal(err)
	}
	text := readOut(t, dir, report.Files[0])
	ids := importID.FindAllStringSubmatch(text, -1)
	if len(ids) != 2 || ids[0][1] != ids[1][1] || ids[1][1] != `"`+res.ARN+`"` {
		t.Fatalf("import ids = %v\n%s", ids, text)
	}
	if !hasAssign(text, "create_listener", "true") {
		t.Fatalf("unit does not set create_listener = true\n%s", text)
	}
}
