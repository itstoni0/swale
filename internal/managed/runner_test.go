package managed_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/managed"
)

// ExecRunner implements the command runner.
var _ managed.Runner = managed.ExecRunner{}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
}

func shellQuote(t *testing.T, path string) string {
	t.Helper()
	if strings.Contains(path, "'") {
		t.Fatalf("path %q contains a quote", path)
	}
	return "'" + path + "'"
}

// resolvePath returns path with all symbolic links resolved.
func resolvePath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve path %q: %v", path, err)
	}
	return resolved
}

func installPair(t *testing.T, body string) (bin, work, sentinel string) {
	t.Helper()
	bin = t.TempDir()
	work = t.TempDir()
	sentinel = filepath.Join(work, "ran")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > " + shellQuote(t, sentinel) + "\nexit 0\n"
	if body != "" {
		script = body
	}
	writeScript(t, filepath.Join(bin, "terraform"), script)
	writeScript(t, filepath.Join(bin, "terragrunt"), script)
	t.Setenv("PATH", bin)
	return bin, work, sentinel
}

func sentinelAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		data, readErr := os.ReadFile(path)
		t.Fatalf("command ran: %s (read %v)", data, readErr)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestExecRunnerRefusesStateWrite(t *testing.T) {
	_, work, sentinel := installPair(t, "")
	refused := []struct {
		name string
		args []string
	}{
		{name: "terraform", args: []string{"apply"}},
		{name: "terraform", args: []string{"apply", "-auto-approve"}},
		{name: "terraform", args: []string{"destroy"}},
		{name: "terraform", args: []string{"import", "aws_vpc.main", "vpc-sample"}},
		{name: "terraform", args: []string{"taint", "aws_vpc.main"}},
		{name: "terraform", args: []string{"untaint", "aws_vpc.main"}},
		{name: "terraform", args: []string{"refresh"}},
		{name: "terraform", args: []string{"force-unlock", "lock"}},
		{name: "terraform", args: []string{"state", "rm", "aws_vpc.main"}},
		{name: "terraform", args: []string{"state", "mv", "a", "b"}},
		{name: "terraform", args: []string{"state", "push", "state.json"}},
		{name: "terraform", args: []string{"plan"}},
		{name: "terraform", args: []string{"show"}},
		{name: "terraform", args: []string{"show", "json"}},
		{name: "terraform"},
		{name: "terragrunt", args: []string{"apply"}},
		{name: "terragrunt", args: []string{"destroy"}},
		{name: "terragrunt", args: []string{"import", "aws_vpc.main", "vpc-sample"}},
		{name: "terragrunt", args: []string{"taint", "aws_vpc.main"}},
		{name: "terragrunt", args: []string{"untaint", "aws_vpc.main"}},
		{name: "terragrunt", args: []string{"refresh"}},
		{name: "terragrunt", args: []string{"force-unlock", "lock"}},
		{name: "terragrunt", args: []string{"state", "rm", "aws_vpc.main"}},
		{name: "terragrunt", args: []string{"state", "mv", "a", "b"}},
		{name: "terragrunt", args: []string{"state", "push", "state.json"}},
		{name: "terragrunt", args: []string{"find"}},
		{name: "terragrunt", args: []string{"find", "--json", "--hidden"}},
		{name: "Terraform", args: []string{"show", "-json"}},
		{name: "bash", args: []string{"-c", "echo"}},
		{name: ""},
	}
	for _, tc := range refused {
		t.Run(commandLine(tc.name, tc.args), func(t *testing.T) {
			if err := os.Remove(sentinel); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			_, err := managed.ExecRunner{}.Run(context.Background(), work, tc.name, tc.args...)
			if !errors.Is(err, managed.ErrNotAllowlisted) {
				t.Fatalf("error %v, want %v", err, managed.ErrNotAllowlisted)
			}
			if !strings.HasPrefix(err.Error(), "run command:") {
				t.Fatalf("error %q does not start with %q", err, "run command:")
			}
			sentinelAbsent(t, sentinel)
		})
	}
}

func TestExecRunnerAllowsReadOnlyCommands(t *testing.T) {
	bin, work, sentinel := installPair(t, "")
	allowed := []struct {
		name string
		args []string
	}{
		{name: filepath.Join(bin, "terraform"), args: []string{"show", "-json"}},
		{name: "terraform", args: []string{"state", "pull"}},
		{name: "terragrunt", args: []string{"show", "-json"}},
		{name: "terragrunt", args: []string{"state", "pull"}},
		{name: "terragrunt", args: []string{"find", "--json"}},
	}
	for _, tc := range allowed {
		t.Run(commandLine(tc.name, tc.args), func(t *testing.T) {
			if err := os.Remove(sentinel); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			out, err := managed.ExecRunner{}.Run(context.Background(), work, tc.name, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 0 {
				t.Fatalf("stdout = %q, want empty", out)
			}
			if _, err := os.Stat(sentinel); err != nil {
				t.Fatalf("command did not run: %v", err)
			}
		})
	}
}

func TestExecRunnerHidesAWSCredentials(t *testing.T) {
	bin := t.TempDir()
	work := t.TempDir()
	envFile := filepath.Join(work, "env.txt")
	pwdFile := filepath.Join(work, "pwd.txt")
	script := "#!/bin/sh\n" +
		"pwd > " + shellQuote(t, pwdFile) + "\n" +
		"printf '%s\\n' " +
		"\"PATH=$PATH\" " +
		"\"HOME=$HOME\" " +
		"\"TMPDIR=$TMPDIR\" " +
		"\"AWS_ACCESS_KEY_ID=$AWS_ACCESS_KEY_ID\" " +
		"\"AWS_SECRET_ACCESS_KEY=$AWS_SECRET_ACCESS_KEY\" " +
		"\"AWS_SESSION_TOKEN=$AWS_SESSION_TOKEN\" " +
		"\"AWS_PROFILE=$AWS_PROFILE\" " +
		"\"TF_CLI_ARGS=$TF_CLI_ARGS\" " +
		"\"TF_CLI_ARGS_show=$TF_CLI_ARGS_show\" " +
		"\"TF_IN_AUTOMATION=$TF_IN_AUTOMATION\" " +
		"\"TF_INPUT=$TF_INPUT\" " +
		"\"NO_COLOR=$NO_COLOR\" " +
		"\"TG_NO_COLOR=$TG_NO_COLOR\" " +
		"\"AWS_EC2_METADATA_DISABLED=$AWS_EC2_METADATA_DISABLED\" " +
		"\"AWS_CONFIG_FILE=$AWS_CONFIG_FILE\" " +
		"\"AWS_SHARED_CREDENTIALS_FILE=$AWS_SHARED_CREDENTIALS_FILE\" " +
		"> " + shellQuote(t, envFile) + "\n" +
		"printf '%s' '{\"ok\":true}'\n"
	writeScript(t, filepath.Join(bin, "terraform"), script)
	t.Setenv("PATH", bin)
	t.Setenv("AWS_ACCESS_KEY_ID", "should-not-pass")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "should-not-pass")
	t.Setenv("AWS_SESSION_TOKEN", "should-not-pass")
	t.Setenv("AWS_PROFILE", "real-profile")
	t.Setenv("TF_CLI_ARGS", "apply")
	t.Setenv("TF_CLI_ARGS_show", "-refresh")

	out, err := managed.ExecRunner{}.Run(context.Background(), work, "terraform", "show", "-json")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"ok":true}` {
		t.Fatalf("stdout = %q", out)
	}
	pwd, err := os.ReadFile(pwdFile)
	if err != nil {
		t.Fatal(err)
	}
	// On macOS, /var is a symbolic link to /private/var.
	// The child reports the physical path, so compare resolved paths.
	gotDir := resolvePath(t, strings.TrimSpace(string(pwd)))
	wantDir := resolvePath(t, work)
	if gotDir != wantDir {
		t.Fatalf("working directory = %q, want %q", gotDir, wantDir)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, secret := range []string{"should-not-pass", "real-profile", "TF_CLI_ARGS=apply", "TF_CLI_ARGS_show=-refresh"} {
		if strings.Contains(text, secret) {
			t.Fatalf("environment contains %q\n%s", secret, text)
		}
	}
	for _, line := range []string{
		"PATH=" + bin,
		"HOME=" + os.Getenv("HOME"),
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
		"NO_COLOR=1",
		"TG_NO_COLOR=1",
		"AWS_EC2_METADATA_DISABLED=true",
		"AWS_CONFIG_FILE=/dev/null",
		"AWS_SHARED_CREDENTIALS_FILE=/dev/null",
	} {
		if !strings.Contains(text, line) {
			t.Fatalf("environment lacks %q\n%s", line, text)
		}
	}
}

func TestExecRunnerReportsStderr(t *testing.T) {
	bin := t.TempDir()
	work := t.TempDir()
	script := "#!/bin/sh\necho forced-failure >&2\nexit 3\n"
	writeScript(t, filepath.Join(bin, "terraform"), script)
	t.Setenv("PATH", bin)
	_, err := managed.ExecRunner{}.Run(context.Background(), work, "terraform", "show", "-json")
	if err == nil {
		t.Fatal("got no error")
	}
	if errors.Is(err, managed.ErrNotAllowlisted) {
		t.Fatal(err)
	}
	if !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("error %q does not name the exit status", err)
	}
	if !strings.Contains(err.Error(), "forced-failure") {
		t.Fatalf("error %q does not contain stderr", err)
	}
}

func TestExecRunnerMissingBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := managed.ExecRunner{}.Run(context.Background(), t.TempDir(), "terraform", "show", "-json")
	if err == nil {
		t.Fatal("got no error")
	}
	if errors.Is(err, managed.ErrNotAllowlisted) {
		t.Fatal(err)
	}
	if !strings.Contains(err.Error(), "executable file not found") {
		t.Fatalf("error %q, want a missing executable", err)
	}
	if strings.Contains(err.Error(), "forced-failure") {
		t.Fatalf("error %q contains stderr from another test", err)
	}
}

func TestExecRunnerRejectsNilContext(t *testing.T) {
	_, work, sentinel := installPair(t, "")
	_, err := managed.ExecRunner{}.Run(nil, work, "terraform", "show", "-json")
	if !errors.Is(err, managed.ErrNilContext) {
		t.Fatalf("error %v, want %v", err, managed.ErrNilContext)
	}
	sentinelAbsent(t, sentinel)
}

func TestExecRunnerHonorsContext(t *testing.T) {
	bin := t.TempDir()
	work := t.TempDir()
	writeScript(t, filepath.Join(bin, "terraform"), "#!/bin/sh\n/bin/sleep 30\n")
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := managed.ExecRunner{}.Run(ctx, work, "terraform", "show", "-json")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("got no error")
	}
	if errors.Is(err, managed.ErrNotAllowlisted) {
		t.Fatal(err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("context did not stop the command, elapsed %s, err %v", elapsed, err)
	}
}

// envProbe installs terraform and terragrunt scripts that record their environment.
// Each run appends one line per variable to the file that envProbe returns.
// A variable that is not set shows as <unset>.
func envProbe(t *testing.T) (work, envFile string) {
	t.Helper()
	bin := t.TempDir()
	work = t.TempDir()
	envFile = filepath.Join(work, "env.txt")
	vars := []string{
		"AWS_PROFILE", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"AWS_EC2_METADATA_DISABLED", "TG_BACKEND_BOOTSTRAP", "TF_CLI_ARGS_init",
		"TF_PLUGIN_CACHE_DIR",
	}
	script := "#!/bin/sh\n"
	for _, name := range vars {
		script += "printf '%s\\n' \"" + name + "=${" + name + "-<unset>}\" >> " + shellQuote(t, envFile) + "\n"
	}
	writeScript(t, filepath.Join(bin, "terraform"), script)
	writeScript(t, filepath.Join(bin, "terragrunt"), script)
	t.Setenv("PATH", bin)
	return work, envFile
}

// runProbe runs one command and returns the environment that the command saw.
func runProbe(t *testing.T, runner managed.ExecRunner, work, envFile, name string, args ...string) string {
	t.Helper()
	if err := os.Remove(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := runner.Run(context.Background(), work, name, args...); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// setDiscoveryEnv sets the discovery credentials and the user AWS files in the Swale environment.
func setDiscoveryEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "discovery-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "discovery-secret")
	t.Setenv("AWS_SESSION_TOKEN", "discovery-token")
	t.Setenv("AWS_PROFILE", "discovery-profile")
	t.Setenv("AWS_CONFIG_FILE", "/user/aws/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/user/aws/credentials")
}

func assertLines(t *testing.T, env string, want []string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(env, line+"\n") {
			t.Fatalf("environment lacks %q\n%s", line, env)
		}
	}
	for _, secret := range []string{"discovery-key", "discovery-secret", "discovery-token", "discovery-profile"} {
		if strings.Contains(env, secret) {
			t.Fatalf("environment contains %q\n%s", secret, env)
		}
	}
}

func TestExecRunnerGivesStateProfileOnlyToStateRead(t *testing.T) {
	work, envFile := envProbe(t)
	setDiscoveryEnv(t)
	runner := managed.ExecRunner{StateProfile: "state-reader"}

	stateRead := []struct {
		name string
		args []string
	}{
		{name: "terragrunt", args: []string{"show", "-json"}},
		{name: "terragrunt", args: []string{"state", "pull"}},
		{name: "terraform", args: []string{"show", "-json"}},
		{name: "terraform", args: []string{"state", "pull"}},
	}
	for _, tc := range stateRead {
		t.Run(commandLine(tc.name, tc.args), func(t *testing.T) {
			env := runProbe(t, runner, work, envFile, tc.name, tc.args...)
			assertLines(t, env, []string{
				"AWS_PROFILE=state-reader",
				"AWS_CONFIG_FILE=/user/aws/config",
				"AWS_SHARED_CREDENTIALS_FILE=/user/aws/credentials",
				"AWS_ACCESS_KEY_ID=<unset>",
				"AWS_SECRET_ACCESS_KEY=<unset>",
				"AWS_SESSION_TOKEN=<unset>",
				"AWS_EC2_METADATA_DISABLED=true",
				"TG_BACKEND_BOOTSTRAP=false",
				"TF_CLI_ARGS_init=-lock=false",
			})
		})
	}

	t.Run("terragrunt find --json", func(t *testing.T) {
		env := runProbe(t, runner, work, envFile, "terragrunt", "find", "--json")
		assertLines(t, env, []string{
			"AWS_PROFILE=<unset>",
			"AWS_CONFIG_FILE=/dev/null",
			"AWS_SHARED_CREDENTIALS_FILE=/dev/null",
			"AWS_ACCESS_KEY_ID=<unset>",
			"TG_BACKEND_BOOTSTRAP=false",
			"TF_CLI_ARGS_init=-lock=false",
		})
	})

	refused := [][]string{
		{"terragrunt", "apply"},
		{"terragrunt", "init"},
		{"terragrunt", "plan"},
		{"terragrunt", "state", "push", "state.json"},
		{"terragrunt", "force-unlock", "lock"},
		{"terraform", "init"},
		{"terraform", "show"},
		{"aws", "s3", "cp", "s3://bucket/key", "-"},
	}
	for _, cmd := range refused {
		t.Run("refused "+commandLine(cmd[0], cmd[1:]), func(t *testing.T) {
			if err := os.Remove(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			_, err := runner.Run(context.Background(), work, cmd[0], cmd[1:]...)
			if !errors.Is(err, managed.ErrNotAllowlisted) {
				t.Fatalf("error %v, want %v", err, managed.ErrNotAllowlisted)
			}
			sentinelAbsent(t, envFile)
		})
	}
}

func TestExecRunnerStateProfileUsesDefaultAWSFiles(t *testing.T) {
	work, envFile := envProbe(t)
	setDiscoveryEnv(t)
	if err := os.Unsetenv("AWS_CONFIG_FILE"); err != nil {
		t.Fatal(err)
	}
	if err := os.Unsetenv("AWS_SHARED_CREDENTIALS_FILE"); err != nil {
		t.Fatal(err)
	}
	env := runProbe(t, managed.ExecRunner{StateProfile: "state-reader"}, work, envFile, "terragrunt", "show", "-json")
	assertLines(t, env, []string{
		"AWS_PROFILE=state-reader",
		"AWS_CONFIG_FILE=<unset>",
		"AWS_SHARED_CREDENTIALS_FILE=<unset>",
	})
}

func TestExecRunnerWithoutStateProfileHidesCredentials(t *testing.T) {
	work, envFile := envProbe(t)
	setDiscoveryEnv(t)
	for _, args := range [][]string{{"show", "-json"}, {"state", "pull"}, {"find", "--json"}} {
		env := runProbe(t, managed.ExecRunner{}, work, envFile, "terragrunt", args...)
		assertLines(t, env, []string{
			"AWS_PROFILE=<unset>",
			"AWS_CONFIG_FILE=/dev/null",
			"AWS_SHARED_CREDENTIALS_FILE=/dev/null",
			"TG_BACKEND_BOOTSTRAP=false",
			"TF_CLI_ARGS_init=-lock=false",
			"TF_PLUGIN_CACHE_DIR=<unset>",
		})
	}
}

func TestExecRunnerSetsThePluginCache(t *testing.T) {
	work, envFile := envProbe(t)
	t.Setenv("TF_PLUGIN_CACHE_DIR", "/user/plugin-cache")
	runner := managed.ExecRunner{PluginCacheDir: "/scan/plugin-cache"}
	for _, args := range [][]string{{"show", "-json"}, {"state", "pull"}, {"find", "--json"}} {
		env := runProbe(t, runner, work, envFile, "terragrunt", args...)
		assertLines(t, env, []string{"TF_PLUGIN_CACHE_DIR=/scan/plugin-cache"})
	}
	// Without a plugin cache, the command does not get the plugin cache of the Swale process.
	env := runProbe(t, managed.ExecRunner{}, work, envFile, "terragrunt", "show", "-json")
	assertLines(t, env, []string{"TF_PLUGIN_CACHE_DIR=<unset>"})
}

func TestExecRunnerRejectsInvalidStateProfile(t *testing.T) {
	_, work, sentinel := installPair(t, "")
	for _, profile := range []string{" ", " state", "state ", "state reader", "state\treader", "state\nreader", "state\x00", "state\x7f"} {
		t.Run(strings.ToValidUTF8(profile, "?"), func(t *testing.T) {
			_, err := managed.ExecRunner{StateProfile: profile}.Run(context.Background(), work, "terragrunt", "show", "-json")
			if !errors.Is(err, managed.ErrInvalidProfile) {
				t.Fatalf("error %v, want %v", err, managed.ErrInvalidProfile)
			}
			sentinelAbsent(t, sentinel)
		})
	}
}

func TestCheckProfile(t *testing.T) {
	for _, profile := range []string{"", "state-reader", "org/state.reader@prod", "a=b"} {
		if err := managed.CheckProfile(profile); err != nil {
			t.Fatalf("CheckProfile(%q) = %v", profile, err)
		}
	}
	if err := managed.CheckProfile("two words"); !errors.Is(err, managed.ErrInvalidProfile) || !strings.Contains(err.Error(), `"two words"`) {
		t.Fatalf("CheckProfile error = %v", err)
	}
}
