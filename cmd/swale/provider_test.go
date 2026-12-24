package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/gcpread/gcptest"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/report"
	"github.com/itstoni0/swale/internal/watch"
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

// mobileAnswers gives one answer for each call of the mobile side of a project.
// Two answers hold a key value that the API does not send, so that a test can look for it.
var mobileAnswers = map[string]string{
	gcpread.HostResourceManager + "/v3/projects/sample-project:getIamPolicy":           `{"etag":"x","bindings":[{"role":"roles/viewer","members":["user:ada@example.com"]}]}`,
	gcpread.HostFirebase + "/v1beta1/projects/sample-project":                          `{"projectId":"sample-project"}`,
	gcpread.HostFirebase + "/v1beta1/projects/sample-project/androidApps":              `{"apps":[{"name":"projects/sample-project/androidApps/1:2:android:3","appId":"1:2:android:3","apiKeyId":"uid-1"}]}`,
	gcpread.HostFirebase + "/v1beta1/projects/sample-project/iosApps":                  `{"apps":[{"name":"projects/sample-project/iosApps/1:2:ios:3","appId":"1:2:ios:3"}]}`,
	gcpread.HostAPIKeys + "/v2/projects/sample-project/locations/global/keys":          `{"keys":[{"name":"projects/123456789012/locations/global/keys/android","uid":"uid-1","keyString":"key-secret"}]}`,
	gcpread.HostIAM + "/v1/projects/sample-project/serviceAccounts":                    `{"accounts":[{"projectId":"sample-project","email":"a@example.com"}]}`,
	gcpread.HostIAM + "/v1/projects/sample-project/serviceAccounts/a@example.com/keys": `{"keys":[{"name":"projects/sample-project/serviceAccounts/a@example.com/keys/ab","keyType":"USER_MANAGED","privateKeyData":"key-secret"}]}`,
	gcpread.HostIAM + "/v1/projects/sample-project/roles":                              `{"roles":[{"name":"projects/sample-project/roles/reader"}]}`,
}

func TestDiscoverGoogleCloud(t *testing.T) {
	ctx, repo, dir := t.Context(), t.TempDir(), t.TempDir()
	fakeTerragrunt(t, repo)
	services, status, refused := []string{"iam", "run"}, http.StatusOK, ""
	orig := gcpTransport
	t.Cleanup(func() { gcpTransport = orig })
	gcpTransport = gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == refused {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if answer, ok := mobileAnswers[r.Host+r.URL.Path]; ok {
			fmt.Fprint(w, answer)
			return
		}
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
	if want := `"google_project/projects/sample-project","google_project_iam_custom_role/projects/sample-project/roles/reader","google_project_iam_member/sample-project/roles/viewer/user:ada@example.com","google_project_service/sample-project/iam.googleapis.com","google_project_service/sample-project/run.googleapis.com",`; !strings.Contains(out.String(), want) {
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

	// The report grades the project.
	// The API key has no restriction, and the service account key has no date.
	grade := func(want ...string) {
		t.Helper()
		out.Reset()
		if err := run(ctx, []string{"report", "-dir", dir}, &out); err != nil {
			t.Fatal(err)
		}
		var findings []report.Finding
		if err := json.Unmarshal(out.Bytes(), &findings); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range findings {
			got = append(got, strings.TrimSpace(f.Rule+" "+strings.Split(f.Resource, "/")[0]+" "+f.Result))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("report = %q, want %q", got, want)
		}
	}
	grade("SWL-GCP-001 google_apikeys_key", "SWL-GCP-002 google_service_account_key not-read")

	// When the API refuses the API keys, the rule for the API keys tells it and keeps the old finding.
	refused = gcpread.HostAPIKeys
	if err := discover(); err == nil {
		t.Fatal("a scan with a refused call passed")
	}
	grade("SWL-GCP-001 google_apikeys_key", "SWL-GCP-001 google_project not-read", "SWL-GCP-002 google_service_account_key not-read")

	// Generate names each type that has no mapping.
	if err := run(ctx, []string{"generate", "-dir", dir}, io.Discard); err == nil || !strings.Contains(err.Error(), "google_project, google_project_iam_custom_role, google_project_iam_member, google_project_service") {
		t.Fatalf("generate = %v", err)
	}

	// The store holds no token and no secret label value.
	files, err := filepath.Glob(filepath.Join(dir, storeDir, "*"))
	if err != nil || len(files) != 11 {
		t.Fatalf("store files = %v, %v", files, err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil || strings.Contains(string(data), gcptest.Token) || strings.Contains(string(data), "label-secret") || strings.Contains(string(data), "key-secret") {
			t.Fatalf("%s holds a secret value: %v", file, err)
		}
	}
	inv, err := current(ctx, filepath.Join(dir, storeDir))
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range inv.Resources {
		if res.Type == "google_project" && res.Tags["api_token"] != inventory.Redacted {
			t.Fatalf("project = %+v", res)
		}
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

// TestDisabledAPIFailsOneSource disables one API at a time after a complete scan.
// The state of one plain Terraform root holds the Firebase project and the API key.
func TestDisabledAPIFailsOneSource(t *testing.T) {
	ctx, repo, dir := t.Context(), t.TempDir(), t.TempDir()
	fakeTerragrunt(t, repo)
	state := `{"version":4,"resources":[
		{"mode":"managed","type":"google_firebase_project","instances":[{"attributes":{"id":"projects/sample-project"}}]},
		{"mode":"managed","type":"google_apikeys_key","instances":[{"attributes":{"id":"projects/sample-project/locations/global/keys/android","key_string":"key-secret"}}]}]}`
	if err := os.WriteFile(filepath.Join(repo, "terraform.tfstate"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	disabled := ""
	orig := gcpTransport
	t.Cleanup(func() { gcpTransport = orig })
	gcpTransport = gcptest.Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if disabled != "" && strings.HasPrefix(r.Host+r.URL.Path, disabled) {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"status":"PERMISSION_DENIED","message":"key-secret","details":[{"reason":"SERVICE_DISABLED"}]}}`)
			return
		}
		answer, ok := mobileAnswers[r.Host+r.URL.Path]
		if !ok {
			answer = `{"name":"projects/123456789012","projectId":"sample-project"}`
		}
		fmt.Fprint(w, answer)
	}))
	args := []string{"discover", "-provider", "gcp", "-project", "sample-project", "-dir", dir, "-repo", repo}
	var out bytes.Buffer
	if err := run(ctx, args, &out); err != nil {
		t.Fatal(err)
	}
	inv, err := current(ctx, filepath.Join(dir, storeDir))
	if err != nil || len(inv.Resources) != 9 {
		t.Fatalf("inventory = %+v, %v", inv.Resources, err)
	}
	for _, res := range inv.Resources {
		want := inventory.StatusUnmanaged
		if res.Type == "google_firebase_project" || res.Type == "google_apikeys_key" {
			want = inventory.StatusManaged
		}
		if res.Managed != want {
			t.Errorf("%s/%s is %s, want %s", res.Type, res.ID, res.Managed, want)
		}
	}
	for source, url := range map[string]string{
		"firebase":         gcpread.HostFirebase,
		"api-keys":         gcpread.HostAPIKeys,
		"service-accounts": gcpread.HostIAM + "/v1/projects/sample-project/serviceAccounts",
		"custom-roles":     gcpread.HostIAM + "/v1/projects/sample-project/roles",
		"project-iam":      gcpread.HostResourceManager + "/v3/projects/sample-project:getIamPolicy",
	} {
		disabled = url
		out.Reset()
		err := run(ctx, args, &out)
		if !errors.Is(err, gcpread.ErrAPIDisabled) || strings.Contains(err.Error(), "key-secret") {
			t.Fatalf("%s: error = %v", source, err)
		}
		if !strings.Contains(out.String(), `"failed":["`+source+`"]`) || !strings.Contains(out.String(), `"removed":[]`) {
			t.Fatalf("%s: summary = %s", source, out.String())
		}
	}
	if after, err := current(ctx, filepath.Join(dir, storeDir)); err != nil || len(after.Resources) != len(inv.Resources) {
		t.Fatalf("a disabled API removed resources: %+v, %v", after.Resources, err)
	}
}

// TestPlainRootErrorDoesNotNameTheStateProfile makes sure that the hint is only for a Terragrunt unit.
func TestPlainRootErrorDoesNotNameTheStateProfile(t *testing.T) {
	repo := t.TempDir()
	fakeTerragrunt(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "main.tf"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := workspace{repo: repo}.mark(t.Context(), inventory.Inventory{})
	if err == nil || !strings.Contains(err.Error(), "no local state file exists") || strings.Contains(err.Error(), "-state-profile") {
		t.Fatalf("error = %v", err)
	}
}

// A store with only AWS resources gives the same report bytes with each scan log that an AWS scan can leave.
func TestReportOfAnAWSStoreDoesNotUseTheScanLog(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	store, err := inventory.Open(filepath.Join(dir, storeDir))
	if err != nil {
		t.Fatal(err)
	}
	vpc := inventory.Resource{Type: "aws_vpc", ID: "vpc-1", Account: "123456789012", Region: "eu-west-1", Managed: inventory.StatusUnknown}
	if _, _, err := store.Put(ctx, inventory.Change{Resource: vpc, Author: "ada", Reason: "test", Source: inventory.SourcePoll}); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, watch.LogFile)
	var first string
	for i, text := range []string{"", `{"time":"2026-12-01T10:00:00Z","failed":["s3"],"error":"scan: source s3"}` + "\n", "not JSON\n"} {
		if i > 0 {
			if err := os.WriteFile(log, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := run(ctx, []string{"report", "-dir", dir}, io.Discard); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "report.json"))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = string(data)
		}
		if string(data) != first || !strings.Contains(first, "SWL-NET-001") || strings.Contains(first, "GCP") || strings.Contains(first, "result") {
			t.Fatalf("report with the log %q = %s", text, data)
		}
	}

	// Swale must not hide a log that it cannot read.
	if err := errors.Join(os.Remove(log), os.Mkdir(log, 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"report", "-dir", dir}, io.Discard); err == nil || !strings.Contains(err.Error(), "scan log") {
		t.Fatalf("report with a log that is a directory = %v", err)
	}
}
