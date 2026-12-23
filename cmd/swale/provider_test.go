package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/gcpread/gcptest"
	"github.com/itstoni0/swale/internal/inventory"
)

func TestProviderFlags(t *testing.T) {
	dir := t.TempDir()
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-provider", "azure"}, `unknown provider "azure"`},
		{[]string{"-provider", "gcp"}, "-provider gcp needs -project"},
		{[]string{"-project", "sample-project"}, "-project needs -provider gcp"},
		{[]string{"-provider", "gcp", "-project", "123456789012"}, "project ID is not valid"},
	} {
		for _, op := range []string{"discover", "watch", "mcp"} {
			err := run(t.Context(), append([]string{op, "-dir", dir}, test.args...), io.Discard)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("%s %v = %v", op, test.args, err)
			}
		}
	}
	if err := run(t.Context(), []string{"report", "-provider", "aws"}, io.Discard); err == nil {
		t.Fatal("report accepted -provider")
	}
}

func TestDiscoverGoogleCloud(t *testing.T) {
	ctx, repo, dir := t.Context(), t.TempDir(), t.TempDir()
	fakeTerragrunt(t, repo)
	services, status := []string{"iam", "run"}, http.StatusOK
	orig := gcpTransport
	t.Cleanup(func() { gcpTransport = orig })
	gcpTransport = gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == gcpread.HostResourceManager {
			fmt.Fprint(w, `{"name":"projects/123456789012","projectId":"sample-project","labels":{"api_token":"label-secret"}}`)
			return
		}
		w.WriteHeader(status)
		var items []string
		for _, name := range services {
			items = append(items, `{"name":"projects/123456789012/services/`+name+`.googleapis.com","state":"ENABLED"}`)
		}
		fmt.Fprintf(w, `{"services":[%s]}`, strings.Join(items, ","))
	}))
	var out bytes.Buffer
	discover := func() error {
		out.Reset()
		return run(ctx, []string{"discover", "-provider", "gcp", "-project", "sample-project", "-dir", dir, "-repo", repo}, &out)
	}
	if err := discover(); err != nil {
		t.Fatal(err)
	}
	if want := `"added":["google_project/projects/sample-project","google_project_service/sample-project/iam.googleapis.com","google_project_service/sample-project/run.googleapis.com"]`; !strings.Contains(out.String(), want) {
		t.Fatalf("first scan = %s", out.String())
	}

	// A failed call records no removal.
	services, status = nil, http.StatusForbidden
	if err := discover(); err == nil || !strings.Contains(out.String(), `"failed":["project"]`) || !strings.Contains(out.String(), `"removed":[]`) {
		t.Fatalf("failed scan = %v, %s", err, out.String())
	}

	// A disabled service is a removal.
	services, status = []string{"iam"}, http.StatusOK
	if err := discover(); err != nil || !strings.Contains(out.String(), `"removed":["google_project_service/sample-project/run.googleapis.com"]`) {
		t.Fatalf("third scan = %v, %s", err, out.String())
	}

	// No rule applies to a Google Cloud resource, and generate names each type that has no mapping.
	out.Reset()
	if err := run(ctx, []string{"report", "-dir", dir}, &out); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("report = %v, %s", err, out.String())
	}
	if err := run(ctx, []string{"generate", "-dir", dir}, io.Discard); err == nil || !strings.Contains(err.Error(), "google_project, google_project_service") {
		t.Fatalf("generate = %v", err)
	}

	// The store holds no token and no secret label value.
	files, err := filepath.Glob(filepath.Join(dir, storeDir, "*"))
	if err != nil || len(files) != 3 {
		t.Fatalf("store files = %v, %v", files, err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil || strings.Contains(string(data), gcptest.Token) || strings.Contains(string(data), "label-secret") {
			t.Fatalf("%s holds a secret value: %v", file, err)
		}
	}
	inv, err := current(ctx, filepath.Join(dir, storeDir))
	if err != nil || inv.Resources[0].Tags["api_token"] != inventory.Redacted {
		t.Fatalf("project = %+v, %v", inv.Resources, err)
	}
}

func TestDiscoverGoogleCloudWithoutCredentials(t *testing.T) {
	t.Setenv(gcpread.TokenEnv, "")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "missing.json"))
	w := workspace{dir: t.TempDir(), provider: providerGCP, project: "sample-project"}
	if _, err := w.run(t.Context(), "discover"); err == nil || !strings.Contains(err.Error(), gcpread.TokenEnv) {
		t.Fatalf("error = %v", err)
	}
}
