//go:build terraform

package managed_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
)

// These tests run the Terraform release on PATH against a false service on a loopback address.
// They use no account and no real credential.

// realState names a provider that Terraform must not install.
const realState = `{"version":4,"terraform_version":"1.13.5","serial":3,"lineage":"sample","outputs":{},"resources":[
	{"mode":"managed","type":"google_firebase_project","name":"a","provider":"provider[\"registry.terraform.io/hashicorp/google-beta\"]","instances":[{"schema_version":0,"attributes":{"id":"projects/sample-project"}}]}],"check_results":null}`

// service starts a false service. It returns the URL and a function that gives the calls.
func service(t *testing.T, answer http.HandlerFunc) (*url.URL, func() []string) {
	t.Helper()
	var lock sync.Mutex
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		lock.Unlock()
		answer(w, r)
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return address, func() []string {
		lock.Lock()
		defer lock.Unlock()
		if len(calls) == 0 {
			t.Fatal("Terraform did not call the service")
		}
		return calls
	}
}

func TestTerraformReadsACloudState(t *testing.T) {
	t.Setenv(tokenVariable, "cloud-secret")
	// An empty value makes Terraform refuse a cloud block with a workspace name. Terraform must not get it.
	t.Setenv("TF_WORKSPACE", "")
	const workspace = "/api/v2/organizations/sample-org/workspaces/sample-app"
	for name, test := range map[string]struct {
		absent string
		want   string
	}{
		"state":        {"", ""},
		"no workspace": {workspace, "the workspace does not exist or the token cannot read it, and Swale does not create a workspace"},
		"no state":     {"/api/v2/workspaces/ws-1/current-state-version", "the backend has no state"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			address, calls := service(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/vnd.api+json")
				w.Header().Set("TFP-API-Version", "2.6")
				answers := map[string]string{
					"/api/v2/ping": "{}",
					"/api/v2/organizations/sample-org/entitlement-set": `{"data":{"id":"org-1","type":"entitlement-sets","attributes":{"operations":true,"state-storage":true}}}`,
					workspace: `{"data":{"id":"ws-1","type":"workspaces","attributes":{"name":"sample-app","terraform-version":"1.13.5"}}}`,
					"/api/v2/workspaces/ws-1/current-state-version": fmt.Sprintf(`{"data":{"id":"sv-1","type":"state-versions","attributes":{"hosted-state-download-url":"http://%s/state"}}}`, r.Host),
					"/state": realState,
				}
				if answers[r.URL.Path] == "" || r.URL.Path == test.absent {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = io.WriteString(w, answers[r.URL.Path])
			})
			remote := managed.Remote{Host: "app.terraform.io", Transport: transport(func(r *http.Request) (*http.Response, error) {
				r.URL.Scheme, r.URL.Host, r.Host = address.Scheme, address.Host, address.Host
				return http.DefaultTransport.RoundTrip(r)
			})}
			status, err := markRemote(t, "main.tf", cloudCode, remote)
			assertRead(t, status, err, test.want)
			for _, call := range calls() {
				if !strings.HasPrefix(call, "GET ") {
					t.Fatalf("Terraform made the call %s", call)
				}
			}
		})
	}
}

func TestTerraformReadsAnS3State(t *testing.T) {
	for name, test := range map[string]struct {
		key    string
		status int
		want   string
	}{
		"default workspace": {"a/x.tfstate", http.StatusOK, ""},
		"other workspace":   {"env:/dev/a/x.tfstate", http.StatusOK, ""},
		"no state":          {"other", http.StatusOK, "workspace default: the backend has no state"},
		// Terraform hides this error, and it then reports only the default workspace.
		"list is refused": {"a/x.tfstate", http.StatusForbidden, "AccessDenied"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			address, calls := service(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Query().Has("list-type") && test.status != http.StatusOK:
					w.WriteHeader(test.status)
					_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`)
				case r.URL.Query().Has("list-type"):
					_, _ = fmt.Fprintf(w, `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IsTruncated>false</IsTruncated><Contents><Key>%s</Key></Contents></ListBucketResult>`, test.key)
				case r.URL.Path == "/sample/"+test.key:
					w.Header().Set("Content-Length", fmt.Sprint(len(realState)))
					if r.Method == http.MethodGet {
						_, _ = io.WriteString(w, realState)
					}
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})
			dir := t.TempDir()
			writeFile(t, dir, "config", "[profile state-reader]\nendpoint_url = "+address.String()+"\naws_access_key_id = test\naws_secret_access_key = test\n", 0o600)
			t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")
			// Terraform can take a lock with these settings, so Swale must not give them to Terraform.
			code := strings.Replace(s3Code, "region", "use_lockfile = true\n    dynamodb_table = \"lock\"\n    region", 1)
			status, err := markRemote(t, "main.tf", code, managed.Remote{Profile: "state-reader"})
			assertRead(t, status, err, test.want)
			for _, call := range calls() {
				if !strings.HasPrefix(call, "GET ") && !strings.HasPrefix(call, "HEAD ") {
					t.Fatalf("Terraform made the call %s", call)
				}
			}
		})
	}
}

// assertRead checks a state that holds the resource when want is empty, or else an error with want.
func assertRead(t *testing.T, status inventory.ManagedStatus, err error, want string) {
	t.Helper()
	switch {
	case want == "" && (err != nil || status != inventory.StatusManaged):
		t.Fatalf("Mark = %s, %v", status, err)
	case want != "" && (err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") || status != inventory.StatusUnknown):
		t.Fatalf("Mark = %s, %v, want an error with %q", status, err, want)
	}
}
