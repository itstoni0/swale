package generate_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/generate"
	"github.com/itstoni0/swale/internal/inventory"
)

// TestGoogleTypeWithoutMapping makes sure that the error names each type once and that the AWS units exist.
func TestGoogleTypeWithoutMapping(t *testing.T) {
	inv := bucketInventory()
	want, err := generate.Write(t.TempDir(), inv, catalog.Public())
	if err != nil {
		t.Fatal(err)
	}
	add := func(typ, id string, status inventory.ManagedStatus) {
		inv.Resources = append(inv.Resources, inventory.Resource{Type: typ, ID: id, Managed: status})
	}
	add("google_project_service", "sample-project/run", inventory.StatusManaged)
	dir := t.TempDir()
	if _, err := generate.Write(dir, inv, catalog.Public()); err != nil {
		t.Fatalf("a managed resource needs no mapping: %v", err)
	}
	add("google_project_service", "sample-project/iam", inventory.StatusUnmanaged)
	add("google_project", "projects/sample-project", inventory.StatusUnmanaged)
	add("google_project_service", "sample-project/dns", inventory.StatusUnmanaged)
	dir = t.TempDir()
	report, err := generate.Write(dir, inv, catalog.Public())
	if !errors.Is(err, generate.ErrNoMapping) || !strings.Contains(err.Error(), ": google_project, google_project_service: ") {
		t.Fatalf("error = %v", err)
	}
	if len(report.Files) == 0 || strings.Join(report.Files, ",") != strings.Join(want.Files, ",") {
		t.Fatalf("files = %v, want %v", report.Files, want.Files)
	}
	if _, err := os.Stat(filepath.Join(dir, report.Files[0])); err != nil {
		t.Fatal(err)
	}
}
