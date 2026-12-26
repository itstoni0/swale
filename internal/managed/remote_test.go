package managed_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
)

const (
	s3Code = "terraform {\n  backend \"s3\" {\n    bucket = \"sample\"\n    key    = \"a/x.tfstate\" # the key\n    region = \"eu-west-1\"\n  }\n}\n"

	cloudCode = "terraform {\n  cloud {\n    organization = \"sample-org\"\n    workspaces {\n      name = \"sample-app\"\n    }\n  }\n}\n"

	// noStateJSON is the output of `terraform state pull` when the backend has no state.
	noStateJSON = `{"version":4,"terraform_version":"1.13.5","serial":0,"lineage":"","outputs":{},"resources":[],"check_results":null}`

	tokenVariable = "TF_TOKEN_app_terraform_io"
)

// transport sends each call for the state host to a test server.
type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

// falseTerraform installs a terraform command that runs body.
// The command appends its arguments, its files, and its environment to the log that falseTerraform returns.
// state gives the output of `state pull`.
func falseTerraform(t *testing.T, state, body string) (log string) {
	t.Helper()
	bin := t.TempDir()
	log = filepath.Join(bin, "log")
	script := "#!/bin/sh\nPATH=/usr/bin:/bin\nexport PATH\n{\n  echo \"args: $*\"\n  echo \"files: $(ls -A | tr '\\n' ' ')\"\n" +
		"  echo \"config: $(cat main.tf.json)\"\n  test ! -f cli.tfrc || cat cli.tfrc\n  env | grep -v '^PATH='\n} >>" + shellQuote(t, log) + "\n" +
		body + "\nif [ \"$1 $2\" = 'state pull' ]; then\ncat <<'JSON'\n" + state + "\nJSON\nfi\n" +
		"if [ \"$1 $2\" = 'workspace list' ]; then\n  echo '* default'\nfi\n"
	writeScript(t, filepath.Join(bin, "terraform"), script)
	t.Setenv("PATH", bin)
	t.Setenv("TMPDIR", t.TempDir())
	return log
}

// markRemote marks one Firebase project with the state of a root at the directory a.
// markRemote fails when Swale leaves a temporary directory or changes the repository.
func markRemote(t *testing.T, name, code string, remote managed.Remote) (inventory.ManagedStatus, error) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "a/"+name, code, 0o600)
	fake := &fakeRunner{out: map[string][]byte{commandKey(root, "terragrunt", "find", "--json"): []byte(noUnits)}}
	got, err := managed.Mark(context.Background(), fake, root, inventory.Inventory{Resources: []inventory.Resource{firebaseProject}}, remote)
	if entries, err := os.ReadDir(filepath.Join(root, "a")); err != nil || len(entries) != 1 {
		t.Fatalf("the repository changed: %v, %v", entries, err)
	}
	if entries, _ := os.ReadDir(os.Getenv("TMPDIR")); len(entries) != 0 {
		t.Fatalf("Swale left %v", entries)
	}
	return got.Resources[0].Managed, err
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// linesWith returns the lines of text that start with prefix, without the prefix.
func linesWith(text, prefix string) []string {
	var out []string
	for line := range strings.Lines(text) {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			out = append(out, strings.TrimSpace(rest))
		}
	}
	return out
}

func TestS3StateIsManaged(t *testing.T) {
	setDiscoveryEnv(t)
	t.Setenv(tokenVariable, "cloud-secret")
	const initLine = "init -no-color -get=false -plugin-dir=plugins"
	for name, test := range map[string]struct{ file, code, prefix string }{
		"HCL":                                  {"main.tf", s3Code, "env:"},
		"JSON":                                 {"main.tf.json", `{"terraform":{"backend":{"s3":[{"bucket":"sample","key":"a/x.tfstate","region":"eu-west-1"}]}}}`, "env:"},
		"settings that do not change the read": {"main.tf", strings.Replace(s3Code, "region", "encrypt = true /* yes */\n use_lockfile = true\n dynamodb_table = \"lock\"\n workspace_key_prefix = \"spaces\"\n region", 1), "spaces"},
	} {
		t.Run(name, func(t *testing.T) {
			// Terraform cannot install the provider that the state names, so init fails and the read continues.
			log := falseTerraform(t, rootStateJSON, `if [ "$1" = init ]; then echo "no provider" >&2; exit 1; fi`)
			status, err := markRemote(t, test.file, test.code, managed.Remote{Profile: "state-reader"})
			if err != nil || status != inventory.StatusManaged {
				t.Fatalf("Mark = %s, %v", status, err)
			}
			text := readLog(t, log)
			if got, want := linesWith(text, "args: "), []string{initLine, "workspace list", initLine, "state pull"}; !slices.Equal(got, want) {
				t.Fatalf("commands = %q", got)
			}
			config := func(prefix string) string {
				return `{"terraform":{"backend":{"s3":{"bucket":"sample","key":"a/x.tfstate","region":"eu-west-1","skip_credentials_validation":true,"skip_requesting_account_id":true,"workspace_key_prefix":"` + prefix + `"}}}}`
			}
			if got, want := linesWith(text, "config: "), []string{config(test.prefix), config(test.prefix), config(test.prefix + "/swale"), config(test.prefix + "/swale")}; !slices.Equal(got, want) {
				t.Fatalf("configuration = %q", got)
			}
			for _, files := range linesWith(text, "files: ") {
				if files != "main.tf.json plugins" {
					t.Fatalf("files = %q", files)
				}
			}
			assertLines(t, text, []string{"AWS_PROFILE=state-reader", "AWS_CONFIG_FILE=/user/aws/config", "TF_CLI_ARGS_init=-lock=false"})
			if strings.Contains(text, "TF_TOKEN") || strings.Contains(text, "cloud-secret") || strings.Contains(text, "TF_WORKSPACE") {
				t.Fatalf("the environment has a cloud setting:\n%s", text)
			}
		})
	}
}

func TestS3Workspaces(t *testing.T) {
	const list = `if [ "$1" = workspace ]; then printf '* default\n  dev\n  live one\n\n'; exit 0; fi` + "\n"
	const other = `{"version":4,"lineage":"x","resources":[]}`
	for name, test := range map[string]struct {
		body   string
		status inventory.ManagedStatus
		want   string
	}{
		// The state of the default workspace can be absent when a different workspace exists.
		"default has no state": {`if [ "$1" = state ] && ! grep -q env:/ main.tf.json; then exit 0; fi`, inventory.StatusManaged, ""},
		"another has no state": {`if [ "$1" = state ] && grep -q env:/dev/ main.tf.json; then exit 0; fi`, inventory.StatusUnknown, "backend s3: workspace dev: the backend has no state"},
		"another holds it":     {`if [ "$1" = state ] && ! grep -q env:/dev/ main.tf.json; then echo '` + other + `'; exit 0; fi`, inventory.StatusManaged, ""},
		"nothing holds it":     {`if [ "$1" = state ]; then echo '` + other + `'; exit 0; fi`, inventory.StatusUnmanaged, ""},
	} {
		t.Run(name, func(t *testing.T) {
			// The grep must not find the prefix that Swale uses to get the list error.
			log := falseTerraform(t, rootStateJSON, list+strings.ReplaceAll(test.body, "grep -q env:/", "grep -q key.:.env:/"))
			status, err := markRemote(t, "main.tf", s3Code, managed.Remote{Profile: "state-reader"})
			if status != test.status || (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Mark = %s, %v", status, err)
			}
			if text := readLog(t, log); test.want == "" && !strings.Contains(text, `"key":"env:/dev/a/x.tfstate"`) || test.want == "" && !strings.Contains(text, `"key":"env:/live one/a/x.tfstate"`) {
				t.Fatalf("a workspace was not read:\n%s", text)
			}
		})
	}
}

func TestCloudStateIsManaged(t *testing.T) {
	setDiscoveryEnv(t)
	for name, test := range map[string]struct{ file, code, host, variable string }{
		"HCL":     {"main.tf", cloudCode, "app.terraform.io", tokenVariable},
		"JSON":    {"main.tf.json", `{"terraform":[{"cloud":{"organization":"sample-org","workspaces":[{"name":"sample-app","project":"sample"}]}}]}`, "app.terraform.io", tokenVariable},
		"private": {"main.tf", strings.Replace(cloudCode, "organization", "hostname = \"tfe.a-b.example\"\n organization", 1), "tfe.a-b.example", "TF_TOKEN_tfe_a__b_example"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(tokenVariable, "other-secret")
			t.Setenv(test.variable, "cloud-secret")
			t.Setenv("TF_WORKSPACE", "")
			log := falseTerraform(t, rootStateJSON, "")
			status, err := markRemote(t, test.file, test.code, managed.Remote{Profile: "state-reader", Host: test.host})
			if err != nil || status != inventory.StatusManaged {
				t.Fatalf("Mark = %s, %v", status, err)
			}
			text := readLog(t, log)
			if got, want := linesWith(text, "args: "), []string{"init -no-color -get=false -plugin-dir=plugins", "state pull"}; !slices.Equal(got, want) {
				t.Fatalf("commands = %q", got)
			}
			config := `{"terraform":{"cloud":{"hostname":"` + test.host + `","organization":"sample-org","workspaces":{"name":"sample-app"}}}}`
			if got := linesWith(text, "config: "); !slices.Equal(got, []string{config, config}) {
				t.Fatalf("configuration = %q", got)
			}
			for _, files := range linesWith(text, "files: ") {
				if files != "cli.tfrc main.tf.json plugins" {
					t.Fatalf("files = %q", files)
				}
			}
			// The token is only in the environment, and Terraform gets the address of the gateway.
			if got := linesWith(text, `host "`+test.host+`" {`); len(got) != 2 {
				t.Fatalf("the CLI configuration does not name the host:\n%s", text)
			}
			if got := linesWith(text, `    "tfe.v2" = "http://127.0.0.1:`); len(got) != 2 || !strings.HasSuffix(got[0], `/api/v2/"`) {
				t.Fatalf("the CLI configuration does not name the gateway:\n%s", text)
			}
			if got := linesWith(text, test.variable+"="); !slices.Equal(got, []string{"cloud-secret", "cloud-secret"}) || strings.Count(text, "cloud-secret") != 2 || strings.Contains(text, "other-secret") {
				t.Fatalf("the token is in a wrong place:\n%s", text)
			}
			if got := linesWith(text, "TF_CLI_CONFIG_FILE="); len(got) != 2 || filepath.Base(got[0]) != "cli.tfrc" {
				t.Fatalf("TF_CLI_CONFIG_FILE = %q", got)
			}
			for _, line := range []string{"TF_WORKSPACE", "AWS_PROFILE"} {
				if strings.Contains(text, line) {
					t.Fatalf("the environment has %s:\n%s", line, text)
				}
			}
			assertLines(t, text, []string{"AWS_CONFIG_FILE=/dev/null", "AWS_SHARED_CREDENTIALS_FILE=/dev/null"})
		})
	}
}

// TestRemoteBlockIsRefused makes sure that Swale refuses each block that it cannot check, before it runs a command.
func TestRemoteBlockIsRefused(t *testing.T) {
	s3 := func(old, new string) string { return strings.Replace(s3Code, old, new, 1) }
	cloud := func(old, new string) string { return strings.Replace(cloudCode, old, new, 1) }
	both := managed.Remote{Profile: "state-reader", Host: "app.terraform.io"}
	for name, test := range map[string]struct {
		code   string
		remote managed.Remote
		want   string
	}{
		"no profile":            {s3Code, managed.Remote{Host: "app.terraform.io"}, "backend s3: remote state was not read: no -state-profile was given"},
		"no host":               {cloudCode, managed.Remote{Profile: "state-reader"}, "backend cloud: remote state was not read: no -state-host was given"},
		"no token":              {cloud("cloud {", "cloud {\n hostname = \"tfe.example.com\""), managed.Remote{Host: "tfe.example.com"}, "TF_TOKEN_tfe_example_com"},
		"other host":            {cloud("cloud {", "cloud {\n hostname = \"evil.example\""), both, "names the host evil.example, and -state-host permits only app.terraform.io"},
		"default host":          {cloudCode, managed.Remote{Host: "tfe.example.com"}, "names the host app.terraform.io, and -state-host permits only tfe.example.com"},
		"host with a path":      {cloud("cloud {", "cloud {\n hostname = \"app.terraform.io/x\""), both, "setting hostname is not valid"},
		"token":                 {cloud("cloud {", "cloud {\n token = \"block-secret\""), both, "does not accept the setting token"},
		"no organization":       {cloud("organization = \"sample-org\"", ""), both, "no setting organization"},
		"organization path":     {cloud("sample-org", "a/../b"), both, "setting organization is not valid"},
		"no workspaces":         {"terraform {\n  cloud {\n    organization = \"a\"\n  }\n}\n", both, "does not have one workspaces block"},
		"tags":                  {cloud("name = \"sample-app\"", "tags = \"x\""), both, "only a workspaces block with a name"},
		"workspace name":        {cloud("\"sample-app\"", "var.name"), both, "workspaces: setting name: the value is not a plain literal"},
		"workspace name path":   {cloud("sample-app", "a/b"), both, "setting name is not valid"},
		"empty backend":         {"terraform {\n  backend \"s3\" {}\n}\n", both, "no setting bucket"},
		"partial backend":       {s3("region = \"eu-west-1\"", ""), both, "no setting region"},
		"expression":            {s3("\"eu-west-1\"", "var.region"), both, "setting region: the value is not a plain literal"},
		"part of an expression": {s3("\"sample\"", "\"sample\" == \"x\" ? \"a\" : \"b\""), both, "setting bucket: the value is not a plain literal"},
		"second line":           {s3("\"sample\"", "\"sample\"\n + 1"), both, "cannot read the block"},
		"template":              {s3("a/x.tfstate", "${path.module}/x"), both, "setting key: the value is not a plain literal"},
		"directive":             {s3("a/x.tfstate", "%{if true}x%{endif}"), both, "setting key: the value is not a plain literal"},
		"escape":                {s3("a/x.tfstate", "a\\u0041"), both, "setting key: the value is not a plain literal"},
		"control character":     {s3("a/x.tfstate", "a\tb"), both, "setting key: the value is not a plain literal"},
		"number":                {s3("\"sample\"", "5"), both, "setting bucket is not valid"},
		"two values":            {s3("bucket", "bucket = \"other\"\n bucket"), both, "setting bucket occurs more than one time"},
		"region is a host":      {s3("eu-west-1", "x.evil.example/"), both, "setting region is not valid"},
		"bucket is an ARN":      {s3("\"sample\"", "\"arn:aws:s3:eu-west-1:000000000000:accesspoint/x\""), both, "setting bucket is not valid"},
		"workspace prefix":      {s3("bucket", "workspace_key_prefix = \"\"\n bucket"), both, "setting workspace_key_prefix is not valid"},
		"access key":            {s3("bucket", "access_key = \"block-secret\"\n bucket"), both, "does not accept the setting access_key"},
		"profile":               {s3("bucket", "profile = \"admin\"\n bucket"), both, "does not accept the setting profile"},
		"role":                  {s3("bucket", "assume_role {\n role_arn = \"x\"\n }\n bucket"), both, "does not accept the setting assume_role"},
		"role as a value":       {s3("bucket", "assume_role = {\n role_arn = \"x\"\n }\n bucket"), both, "setting assume_role"},
		"endpoint":              {s3("bucket", "endpoint = \"https://evil.example\"\n bucket"), both, "does not accept the setting endpoint"},
		"proxy":                 {s3("bucket", "https_proxy = \"https://evil.example\"\n bucket"), both, "does not accept the setting https_proxy"},
		"two backends":          {s3Code + cloudCode, both, "more than one backend block or cloud block"},
		"local expression":      {"terraform {\n  backend \"local\" {\n    path = var.x\n  }\n}\n", both, "backend local: setting path: the value is not a plain literal"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(tokenVariable, "cloud-secret")
			log := falseTerraform(t, rootStateJSON, "")
			status, err := markRemote(t, "main.tf", test.code, test.remote)
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "Terraform root a:") {
				t.Fatalf("error = %v", err)
			}
			if status != inventory.StatusUnknown {
				t.Fatalf("status = %s", status)
			}
			sentinelAbsent(t, log)
		})
	}
	for name, code := range map[string]string{
		"template": `{"terraform":{"backend":{"s3":{"bucket":"sample","key":"${path.module}","region":"eu-west-1"}}}}`,
		"list":     `{"terraform":{"backend":{"s3":[{"bucket":"a"},{"bucket":"b"}]}}}`,
	} {
		t.Run("JSON "+name, func(t *testing.T) {
			log := falseTerraform(t, rootStateJSON, "")
			if _, err := markRemote(t, "main.tf.json", code, both); err == nil || !strings.Contains(err.Error(), "backend s3: ") {
				t.Fatalf("error = %v", err)
			}
			sentinelAbsent(t, log)
		})
	}
}

func TestRemoteStateIsNotRead(t *testing.T) {
	const fail = "echo \"%s failed with $TF_TOKEN_app_terraform_io\" >&2; exit 1"
	remote := managed.Remote{Profile: "state-reader", Host: "app.terraform.io"}
	for name, test := range map[string]struct{ code, state, body, want string }{
		"init fails":            {s3Code, "", "echo \"$1 failed\" >&2; exit 1", "init failed"},
		"list fails":            {s3Code, "", `if [ "$1" = workspace ]; then echo "$1 failed" >&2; exit 1; fi`, "workspace failed"},
		"pull fails":            {s3Code, "", `if [ "$1" = state ]; then echo "$1 failed" >&2; exit 1; fi`, "workspace default: run command: exit status 1: state failed"},
		"no state":              {s3Code, noStateJSON, "", "workspace default: the backend has no state"},
		"no output":             {s3Code, "", "", "the backend has no state"},
		"state is not JSON":     {s3Code, "state-secret", "", "not a Terraform state of version 4"},
		"encrypted state":       {s3Code, `{"version":4,"encrypted_data":"state-secret"}`, "", "not a Terraform state of version 4"},
		"cloud has no state":    {cloudCode, noStateJSON, "", "workspace sample-app of the organization sample-org: the backend has no state"},
		"error holds the token": {cloudCode, "", strings.Replace(fail, "%s", "$1", 1), "init failed with [token]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(tokenVariable, "cloud-secret")
			falseTerraform(t, test.state, test.body)
			status, err := markRemote(t, "main.tf", test.code, remote)
			var unread *managed.UnreadError
			if !errors.As(err, &unread) || !slices.Equal(unread.Roots, []string{"a"}) || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("error = %v", err)
			}
			if status != inventory.StatusUnknown {
				t.Fatalf("status = %s", status)
			}
		})
	}
	t.Run("no temporary directory", func(t *testing.T) {
		falseTerraform(t, "", "")
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
		if _, err := markRemote(t, "main.tf", s3Code, remote); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("error = %v", err)
		}
	})
}

// TestGatewayPassesOnlyGET uses curl in place of Terraform to call the gateway.
func TestGatewayPassesOnlyGET(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is not on PATH")
	}
	const call = `api=$(sed -n 's/.*"tfe.v2" = "\(.*\)"/\1/p' cli.tfrc)` + "\n"
	t.Setenv(tokenVariable, "cloud-secret")
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.String()+" "+r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, rootStateJSON)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	remote := managed.Remote{Host: "app.terraform.io", Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "app.terraform.io" {
			t.Errorf("the gateway calls %s", r.URL)
		}
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}

	falseTerraform(t, "", call+`if [ "$1" = state ]; then `+curl+` -fsS -H "Authorization: Bearer $TF_TOKEN_app_terraform_io" "${api}state?a=b"; exit; fi`)
	status, err := markRemote(t, "main.tf", cloudCode, remote)
	if err != nil || status != inventory.StatusManaged {
		t.Fatalf("Mark = %s, %v", status, err)
	}
	if want := []string{"GET /api/v2/state?a=b Bearer cloud-secret"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %q", calls)
	}

	calls = nil
	falseTerraform(t, "", call+curl+` -fsS -X POST -d '{}' "${api}organizations/sample-org/workspaces" || exit 1`)
	if _, err := markRemote(t, "main.tf", cloudCode, remote); err == nil || !strings.Contains(err.Error(), "the workspace does not exist or the token cannot read it, and Swale does not create a workspace") {
		t.Fatalf("error = %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("a write reached the state host: %q", calls)
	}

	remote.Transport = transport(func(*http.Request) (*http.Response, error) { return nil, errors.New("sample failure") })
	falseTerraform(t, "", call+curl+` -fsS "${api}ping" || exit 1`)
	if _, err := markRemote(t, "main.tf", cloudCode, remote); err == nil || !strings.Contains(err.Error(), "the state host did not answer: sample failure") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckHost(t *testing.T) {
	t.Setenv(tokenVariable, "cloud-secret")
	for _, host := range []string{"", "app.terraform.io"} {
		if err := managed.CheckHost(host); err != nil {
			t.Fatalf("CheckHost(%q) = %v", host, err)
		}
	}
	for _, host := range []string{"https://app.terraform.io", "app.terraform.io/x", "a b", "App.terraform.io", "user@host", "host:443", "-x", "x\n"} {
		if err := managed.CheckHost(host); !errors.Is(err, managed.ErrInvalidHost) {
			t.Fatalf("CheckHost(%q) = %v", host, err)
		}
	}
	if err := managed.CheckHost("tfe.example.com"); !errors.Is(err, managed.ErrNoToken) || !strings.Contains(err.Error(), "TF_TOKEN_tfe_example_com") {
		t.Fatalf("CheckHost = %v", err)
	}
}
