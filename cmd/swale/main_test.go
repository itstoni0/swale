package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/awsread"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
	"github.com/itstoni0/swale/internal/scan"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// seedStore writes one empty inventory store under dir.
func seedStore(t *testing.T, dir string) {
	t.Helper()
	if _, err := inventory.Open(filepath.Join(dir, storeDir)); err != nil {
		t.Fatal(err)
	}
}

func TestCLI(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	for _, args := range [][]string{nil, {"unknown"}, {"report", "-unknown"}, {"report", "extra"}, {"generate", "-dir", dir}} {
		if run(ctx, args, io.Discard) == nil {
			t.Fatal(args)
		}
	}
	err := run(ctx, []string{"report", "-dir", dir}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "run swale discover first") {
		t.Fatalf("report without a store = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, storeDir), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if run(ctx, []string{"report", "-dir", dir}, io.Discard) == nil {
		t.Fatal("accepted a file as the store")
	}
	if err := os.Remove(filepath.Join(dir, storeDir)); err != nil {
		t.Fatal(err)
	}
	seedStore(t, dir)
	if err := os.WriteFile(filepath.Join(dir, storeDir, "bad.jsonl"), []byte("invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if run(ctx, []string{"report", "-dir", dir}, io.Discard) == nil {
		t.Fatal("accepted a corrupt store")
	}
	if err := os.Remove(filepath.Join(dir, storeDir, "bad.jsonl")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for _, op := range []string{"report", "generate"} {
		if err := run(ctx, []string{op, "-dir", dir}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (workspace{dir: dir}).run(ctx, "missing"); err == nil {
		t.Fatal("accepted invalid operation")
	}
	origArgs, origExit := os.Args, exitProcess
	defer func() { os.Args, exitProcess = origArgs, origExit }()
	os.Args = []string{"swale", "missing"}
	called := false
	exitProcess = func(code int) { called = code == 1 }
	main()
	if !called {
		t.Fatal("missing exit status")
	}
	closed, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = closed
	defer func() { os.Stdin = old; closed.Close() }()
	_ = run(ctx, []string{"mcp", "-dir", dir}, io.Discard)
}

// failWriter fails each write.
type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestCLIReportsEncodeError(t *testing.T) {
	dir := t.TempDir()
	seedStore(t, dir)
	if err := run(t.Context(), []string{"report", "-dir", dir}, failWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("error = %v", err)
	}
}

func TestMCPTools(t *testing.T) {
	ctx := t.Context()
	w := workspace{dir: t.TempDir()}
	seedStore(t, w.dir)
	a, b := mcp.NewInMemoryTransports()
	server, err := w.server().Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 13 {
		t.Fatalf("%v %v", list, err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "discover" && (!strings.Contains(tool.Description, "AWS account") || !strings.Contains(tool.Description, "Google Cloud project")) {
			t.Fatalf("discover description = %q", tool.Description)
		}
	}
	for _, name := range []string{"report", "generate"} {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || result.IsError {
			t.Fatalf("%s: %v %v", name, result, err)
		}
	}
}

// offlineAWS makes the AWS SDK load a fixed Region and fake credentials with no network access.
func offlineAWS(t *testing.T) {
	t.Helper()
	for _, k := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_DEFAULT_REGION", "AWS_SESSION_TOKEN"} {
		t.Setenv(k, "")
	}
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

// fakeTerragrunt puts a terragrunt script on PATH that finds no unit.
func fakeTerragrunt(t *testing.T, repo string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "terragrunt"), []byte("#!/bin/sh\necho '[]'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", repo+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func subnets(ids ...string) func(*awsread.Session) []scan.Source {
	return func(*awsread.Session) []scan.Source {
		return []scan.Source{{Name: "network", Types: []string{"aws_subnet"}, Read: func(context.Context) ([]inventory.Resource, error) {
			out := []inventory.Resource{}
			for _, id := range ids {
				out = append(out, inventory.Resource{Type: "aws_subnet", ID: id, Account: "000000000000", Region: "us-east-1", Managed: inventory.StatusUnknown})
			}
			return out, nil
		}}}
	}
}

func TestDiscovery(t *testing.T) {
	ctx := t.Context()
	repo, dir := t.TempDir(), t.TempDir()
	w := workspace{dir: dir, repo: repo}
	origSources, origCaller := sources, callerOf
	defer func() { sources, callerOf = origSources, origCaller }()
	offlineAWS(t)

	t.Setenv("AWS_REGION", "")
	if _, err := w.run(ctx, "discover"); err == nil {
		t.Fatal("accepted missing region")
	}
	t.Setenv("AWS_REGION", "us-east-1")

	// The real caller lookup fails fast against a closed local port.
	t.Setenv("AWS_ENDPOINT_URL", "http://127.0.0.1:1")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	if _, err := w.run(ctx, "discover"); err == nil {
		t.Fatal("accepted a failed caller lookup")
	}
	callerOf = func(context.Context, *awsread.Session) (awsread.Caller, error) {
		return awsread.Caller{AccountID: "000000000000", Region: "us-east-1"}, nil
	}

	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (workspace{dir: filepath.Join(dir, "file"), repo: repo}).run(ctx, "discover"); err == nil {
		t.Fatal("accepted a file as the output directory")
	}
	if err := os.MkdirAll(filepath.Join(dir, "blocked"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blocked", storeDir), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (workspace{dir: filepath.Join(dir, "blocked"), repo: repo}).run(ctx, "discover"); err == nil {
		t.Fatal("accepted a file as the store")
	}

	sources = func(*awsread.Session) []scan.Source { return []scan.Source{{Name: "broken"}} }
	if _, err := w.run(ctx, "discover"); !errors.Is(err, scan.ErrNilDiscoverer) {
		t.Fatalf("invalid source error = %v", err)
	}

	sources = subnets("subnet-1", "subnet-2")
	badRepo := workspace{dir: dir, repo: filepath.Join(dir, "missing")}
	if _, err := badRepo.run(ctx, "discover"); err == nil {
		t.Fatal("accepted missing repository")
	}
	if _, err := os.Stat(filepath.Join(dir, storeDir)); err != nil {
		t.Fatalf("store: %v", err)
	}
	if inv, err := current(ctx, filepath.Join(dir, storeDir)); err != nil || len(inv.Resources) != 0 {
		t.Fatalf("a failed managed check wrote %v, %v", inv, err)
	}

	fakeTerragrunt(t, repo)
	var out bytes.Buffer
	if err := run(ctx, []string{"discover", "-dir", dir, "-repo", repo}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"source":"startup-discovery"`) || !strings.Contains(out.String(), "aws_subnet/subnet-2") {
		t.Fatalf("first summary = %s", out.String())
	}

	sources = subnets("subnet-1")
	out.Reset()
	if err := run(ctx, []string{"discover", "-dir", dir, "-repo", repo}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"removed":["aws_subnet/subnet-2"]`) || !strings.Contains(out.String(), `"source":"poll"`) {
		t.Fatalf("second summary = %s", out.String())
	}
	inv, err := current(ctx, filepath.Join(dir, storeDir))
	if err != nil || len(inv.Resources) != 1 || inv.Resources[0].ID != "subnet-1" {
		t.Fatalf("current = %v, %v", inv, err)
	}
	res, err := w.run(ctx, "generate")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "units")); err != nil {
		t.Fatalf("generate wrote no units: %v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "units", "subnet-subnet-2")); !os.IsNotExist(err) {
		t.Fatalf("generate wrote a unit for a removed resource: %v", err)
	}

	// A failed source still prints the summary and exits with an error.
	failure := errors.New("fixture error")
	sources = func(*awsread.Session) []scan.Source {
		return []scan.Source{{Name: "network", Types: []string{"aws_subnet"}, Read: func(context.Context) ([]inventory.Resource, error) {
			return nil, failure
		}}}
	}
	out.Reset()
	err = run(ctx, []string{"discover", "-dir", dir, "-repo", repo}, &out)
	if !errors.Is(err, failure) || !strings.Contains(out.String(), `"failed":["network"]`) {
		t.Fatalf("failed source = %v, %s", err, out.String())
	}
	if inv, err := current(ctx, filepath.Join(dir, storeDir)); err != nil || len(inv.Resources) != 1 {
		t.Fatalf("a failed source removed resources: %v, %v", inv, err)
	}
}

// stateTerragrunt puts a terragrunt script on PATH that finds one unit.
// The script reads the unit state only when it gets the state-reader profile.
func stateTerragrunt(t *testing.T, repo string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, "remote"), 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$1" in
find) echo '[{"type":"unit","path":"remote"}]' ;;
show)
  if [ "${AWS_PROFILE-}" = state-reader ]; then
    echo '{"values":{"root_module":{"resources":[{"mode":"managed","values":{"id":"subnet-1"}}]}}}'
  else
    echo 'No valid credential sources found' >&2
    exit 1
  fi ;;
*) exit 9 ;;
esac
`
	if err := os.WriteFile(filepath.Join(repo, "terragrunt"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", repo+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestStateProfile(t *testing.T) {
	ctx := t.Context()
	repo, dir := t.TempDir(), t.TempDir()
	origSources, origCaller := sources, callerOf
	defer func() { sources, callerOf = origSources, origCaller }()
	offlineAWS(t)
	t.Setenv("AWS_REGION", "us-east-1")
	callerOf = func(context.Context, *awsread.Session) (awsread.Caller, error) {
		return awsread.Caller{AccountID: "000000000000", Region: "us-east-1"}, nil
	}
	sources = subnets("subnet-1", "subnet-2")
	stateTerragrunt(t, repo)
	store := filepath.Join(dir, storeDir)

	// Without a state profile, the scan names the unit, tells that remote state was not read, and writes nothing.
	err := run(ctx, []string{"discover", "-dir", dir, "-repo", repo}, io.Discard)
	var unread *managed.UnreadError
	if !errors.As(err, &unread) || !reflect.DeepEqual(unread.Units, []string{"remote"}) {
		t.Fatalf("discover without a state profile = %v", err)
	}
	for _, want := range []string{"state could not be read for 1 unit: remote", "remote state was not read", "no -state-profile was given"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
	if inv, err := current(ctx, store); err != nil || len(inv.Resources) != 0 {
		t.Fatalf("an unread state wrote %v, %v", inv, err)
	}

	// A wrong state profile fails with no hint about a missing flag.
	err = run(ctx, []string{"discover", "-dir", dir, "-repo", repo, "-state-profile", "other"}, io.Discard)
	if !errors.As(err, &unread) || strings.Contains(err.Error(), "no -state-profile was given") {
		t.Fatalf("discover with a wrong state profile = %v", err)
	}

	// The state profile reaches the state read.
	if err := run(ctx, []string{"discover", "-dir", dir, "-repo", repo, "-state-profile", "state-reader"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	inv, err := current(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]inventory.ManagedStatus{}
	for _, res := range inv.Resources {
		status[res.ID] = res.Managed
	}
	if want := map[string]inventory.ManagedStatus{"subnet-1": inventory.StatusManaged, "subnet-2": inventory.StatusUnmanaged}; !reflect.DeepEqual(status, want) {
		t.Fatalf("status = %v, want %v", status, want)
	}
}

func TestStateProfileFlag(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	for _, op := range []string{"discover", "watch", "mcp"} {
		err := run(ctx, []string{op, "-dir", dir, "-state-profile", "two words"}, io.Discard)
		if !errors.Is(err, managed.ErrInvalidProfile) {
			t.Fatalf("%s with an invalid state profile = %v", op, err)
		}
	}
	// watch and mcp accept the flag and then check their own flags.
	if err := run(ctx, []string{"watch", "-dir", dir, "-state-profile", "state-reader"}, io.Discard); err == nil || !strings.Contains(err.Error(), "-interval") {
		t.Fatalf("watch with a state profile = %v", err)
	}
	if err := run(ctx, []string{"mcp", "-dir", dir, "-state-profile", "state-reader", "-refresh", "-1s"}, io.Discard); err == nil || !strings.Contains(err.Error(), "-refresh") {
		t.Fatalf("mcp with a state profile = %v", err)
	}
	for _, op := range []string{"report", "generate"} {
		if err := run(ctx, []string{op, "-dir", dir, "-state-profile", "state-reader"}, io.Discard); err == nil || !strings.Contains(err.Error(), "state-profile") {
			t.Fatalf("%s accepted -state-profile: %v", op, err)
		}
	}
}

// TestStateOfPlainRoots makes sure that each flag reaches the state read of a plain Terraform root.
func TestStateOfPlainRoots(t *testing.T) {
	repo := t.TempDir()
	fakeTerragrunt(t, repo)
	// The false terraform command gives a state only with the setting that belongs to the backend.
	script := `#!/bin/sh
case "$1" in
workspace) echo '* default' ;;
state)
  grep -q '"s3"' main.tf.json && id="s3-${AWS_PROFILE-}" || id="cloud-${TF_TOKEN_app_terraform_io-}"
  echo '{"version":4,"lineage":"x","resources":[{"mode":"managed","type":"aws_subnet","instances":[{"attributes":{"id":"'"$id"'"}}]}]}' ;;
esac
`
	for name, text := range map[string]string{
		"terraform":     script,
		"s3/main.tf":    "terraform {\n  backend \"s3\" {\n    bucket = \"sample\"\n    key = \"x\"\n    region = \"us-east-1\"\n  }\n}\n",
		"cloud/main.tf": "terraform {\n  cloud {\n    organization = \"sample\"\n    workspaces {\n      name = \"x\"\n    }\n  }\n}\n",
	} {
		path := filepath.Join(repo, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o700)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TF_TOKEN_app_terraform_io", "sample")
	inv := inventory.Inventory{Resources: []inventory.Resource{{Type: "aws_subnet", ID: "s3-state-reader"}, {Type: "aws_subnet", ID: "cloud-sample"}}}

	_, err := workspace{repo: repo}.mark(t.Context(), inv)
	for _, want := range []string{"root s3: backend s3: remote state was not read: no -state-profile was given", "root cloud: backend cloud: remote state was not read: no -state-host was given"} {
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "Terragrunt") {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
	got, err := workspace{repo: repo, stateProfile: "state-reader", stateHost: "app.terraform.io"}.mark(t.Context(), inv)
	if err != nil || got.Resources[0].Managed != inventory.StatusManaged || got.Resources[1].Managed != inventory.StatusManaged {
		t.Fatalf("mark = %+v, %v", got.Resources, err)
	}
}

func TestStateHostFlag(t *testing.T) {
	t.Setenv("TF_TOKEN_app_terraform_io", "")
	for _, op := range []string{"discover", "watch", "mcp"} {
		if err := run(t.Context(), []string{op, "-dir", t.TempDir(), "-state-host", "https://app.terraform.io"}, io.Discard); !errors.Is(err, managed.ErrInvalidHost) {
			t.Fatalf("%s with an invalid state host = %v", op, err)
		}
		if err := run(t.Context(), []string{op, "-dir", t.TempDir(), "-state-host", "app.terraform.io"}, io.Discard); !errors.Is(err, managed.ErrNoToken) {
			t.Fatalf("%s with no token = %v", op, err)
		}
	}
	if err := run(t.Context(), []string{"report", "-state-host", "app.terraform.io"}, io.Discard); err == nil || !strings.Contains(err.Error(), "state-host") {
		t.Fatalf("report accepted -state-host: %v", err)
	}
}

// repoDigest returns one line for each entry under root, with the mode, the modification time, and the content.
func repoDigest(t *testing.T, root string) []string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := path + " " + info.Mode().String() + " " + info.ModTime().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += " " + string(data)
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

// writingTerragrunt puts a terragrunt script on PATH that finds one unit.
// Like the automatic terraform init, the script writes a lock file and a cache directory into the unit directory.
// The script reads the unit state only when it gets the state-reader profile and a plugin cache directory.
func writingTerragrunt(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
find) echo '[{"type":"unit","path":"remote"}]' ;;
show)
  printf '# changed by init\n' > .terraform.lock.hcl
  mkdir -p .terragrunt-cache/hash && : > .terragrunt-cache/hash/main.tf
  if [ ! -d "${TF_PLUGIN_CACHE_DIR:-}" ]; then
    echo 'no plugin cache directory' >&2
    exit 7
  fi
  if [ "${AWS_PROFILE-}" = state-reader ]; then
    echo '{"values":{"root_module":{"resources":[{"mode":"managed","values":{"id":"subnet-1"}}]}}}'
  else
    echo 'No valid credential sources found' >&2
    exit 1
  fi ;;
*) exit 9 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "terragrunt"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestDiscoveryLeavesTheRepositoryUnchanged(t *testing.T) {
	ctx := t.Context()
	top, dir := t.TempDir(), t.TempDir()
	temp := t.TempDir()
	origSources, origCaller := sources, callerOf
	defer func() { sources, callerOf = origSources, origCaller }()
	offlineAWS(t)
	callerOf = func(context.Context, *awsread.Session) (awsread.Caller, error) {
		return awsread.Caller{AccountID: "000000000000", Region: "us-east-1"}, nil
	}
	sources = subnets("subnet-1", "subnet-2")
	writingTerragrunt(t)
	for rel, data := range map[string]string{
		".git/HEAD":                       "ref: refs/heads/main\n",
		"root.hcl":                        "# root\n",
		"live/remote/terragrunt.hcl":      "# unit\n",
		"live/remote/.terraform.lock.hcl": "# lock\n",
	} {
		path := filepath.Join(top, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	repo := filepath.Join(top, "live")
	before := repoDigest(t, top)
	t.Setenv("TMPDIR", temp)

	check := func(scan string) {
		t.Helper()
		if after := repoDigest(t, top); !reflect.DeepEqual(after, before) {
			t.Fatalf("the %s changed the repository\nbefore: %v\nafter:  %v", scan, before, after)
		}
		entries, err := os.ReadDir(temp)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("the %s left %d temporary entries", scan, len(entries))
		}
	}

	// A failed state read leaves the repository unchanged and removes the copy.
	err := run(ctx, []string{"discover", "-dir", dir, "-repo", repo}, io.Discard)
	var unread *managed.UnreadError
	if !errors.As(err, &unread) || !reflect.DeepEqual(unread.Units, []string{"remote"}) {
		t.Fatalf("discover without a state profile = %v", err)
	}
	check("failed scan")

	// A successful state read leaves the repository unchanged, removes the copy, and marks the resource.
	if err := run(ctx, []string{"discover", "-dir", dir, "-repo", repo, "-state-profile", "state-reader"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	check("scan")
	inv, err := current(ctx, filepath.Join(dir, storeDir))
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]inventory.ManagedStatus{}
	for _, res := range inv.Resources {
		status[res.ID] = res.Managed
	}
	if want := map[string]inventory.ManagedStatus{"subnet-1": inventory.StatusManaged, "subnet-2": inventory.StatusUnmanaged}; !reflect.DeepEqual(status, want) {
		t.Fatalf("status = %v, want %v", status, want)
	}
}
