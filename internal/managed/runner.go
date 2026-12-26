package managed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// These errors tell why the runner refused a command.
var (
	// ErrNotAllowlisted reports that the command is not a read-only command.
	ErrNotAllowlisted = errors.New("command is not allowlisted")

	// ErrInvalidProfile reports that the state profile name has a space or a control character.
	ErrInvalidProfile = errors.New("state profile name is not valid")
)

// Runner runs one command and returns stdout.
// dir is the directory for the command.
type Runner interface {
	// Run runs name with args in dir.
	// Run returns stdout.
	Run(ctx context.Context, dir string, name string, args ...string) ([]byte, error)
}

// ExecRunner runs an allowlisted command.
// ExecRunner gives the command a clean environment.
// The environment never holds the discovery credentials.
//
// StateProfile is the name of the AWS profile that reads remote state.
// ExecRunner gives the profile only to a state-read command.
// These commands are `show -json`, `state pull`, and the `init` and `workspace list` of a plain Terraform root.
// `terragrunt find --json` does not get the profile.
// An empty StateProfile gives no AWS credentials to any command.
//
// PluginCacheDir is the Terraform provider plugin cache directory for each command.
// An empty PluginCacheDir gives the command no plugin cache.
// ExecRunner does not give the plugin cache of the Swale process to a command.
type ExecRunner struct {
	StateProfile   string
	PluginCacheDir string

	// These fields are for the state of a cloud block.
	// cloudHost is the host that can get its token from the Swale environment.
	// cloudAddress is the address of the gateway to that host.
	// cloudConfig is the Terraform CLI configuration file that gives cloudAddress to Terraform.
	cloudHost, cloudAddress, cloudConfig string
}

// Run runs one allowlisted command in dir.
// Run returns the command stdout.
// Run returns an error when the command is not allowlisted.
// Run returns an error when StateProfile is not a valid profile name.
func (r ExecRunner) Run(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	if err := allow(name, args); err != nil {
		return nil, fmt.Errorf("run command: %w", err)
	}
	if err := CheckProfile(r.StateProfile); err != nil {
		return nil, fmt.Errorf("run command: %w", err)
	}
	if ctx == nil {
		return nil, fmt.Errorf("run command: %w", ErrNilContext)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = commandEnv()
	if r.PluginCacheDir != "" {
		cmd.Env = append(cmd.Env, "TF_PLUGIN_CACHE_DIR="+r.PluginCacheDir)
	}
	if r.StateProfile != "" && stateRead(args) {
		cmd.Env = stateEnv(cmd.Env, r.StateProfile)
	}
	token := ""
	if r.cloudHost != "" {
		// Terraform reads no other CLI configuration and no stored login when TF_CLI_CONFIG_FILE is set.
		name := TokenVariable(r.cloudHost)
		token = os.Getenv(name)
		cmd.Env = append(cmd.Env, "TF_CLI_CONFIG_FILE="+r.cloudConfig, name+"="+token)
	}
	// The command uses its own process group.
	// Cancel stops that process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
		return nil
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if token != "" {
			detail = strings.ReplaceAll(detail, token, "[token]")
		}
		if detail == "" {
			return nil, fmt.Errorf("run command: %w", err)
		}
		return nil, fmt.Errorf("run command: %w: %s", err, detail)
	}
	return stdout.Bytes(), nil
}

// allow reports an error when name and args are outside the read-only list.
// The list is `terragrunt find --json`.
// The list is `terragrunt show -json` and `terraform show -json`.
// The list is `terragrunt state pull` and `terraform state pull`.
// The list is `terraform workspace list` and one form of `terraform init`, which Swale runs only in its own directory.
func allow(name string, args []string) error {
	base := filepath.Base(name)
	switch base {
	case "terraform", "terragrunt":
	default:
		return fmt.Errorf("%w: %s", ErrNotAllowlisted, name)
	}
	if len(args) == 2 && args[0] == "show" && args[1] == "-json" {
		return nil
	}
	if len(args) == 2 && args[0] == "state" && args[1] == "pull" {
		return nil
	}
	if base == "terragrunt" && len(args) == 2 && args[0] == "find" && args[1] == "--json" {
		return nil
	}
	if base == "terraform" && (slices.Equal(args, initArgs) || slices.Equal(args, []string{"workspace", "list"})) {
		return nil
	}
	return fmt.Errorf("%w: %s %s", ErrNotAllowlisted, base, strings.Join(args, " "))
}

// stateRead reports whether args is a state-read command.
// Each command in the allowlist reads state, other than `terragrunt find --json`.
// The caller checks the allowlist first.
func stateRead(args []string) bool {
	return args[0] != "find"
}

// CheckProfile returns an error when name is not a valid state profile name.
// An empty name is valid and means no state profile.
// A valid name has no space and no control character.
func CheckProfile(name string) error {
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("%w: %q", ErrInvalidProfile, name)
		}
	}
	return nil
}

// commandEnv returns the environment for a read command.
// commandEnv sets PATH, HOME, and the Terraform automation flags.
// commandEnv sets the AWS credential files to /dev/null.
// commandEnv turns off the Terragrunt backend bootstrap, so that Terragrunt does not create a bucket or a lock table.
// commandEnv turns off the state lock of the automatic `terraform init`.
// `show -json` and `state pull` take no lock.
func commandEnv() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"TMPDIR=" + os.Getenv("TMPDIR"),
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
		"NO_COLOR=1",
		"TG_NO_COLOR=1",
		"AWS_EC2_METADATA_DISABLED=true",
		"AWS_CONFIG_FILE=/dev/null",
		"AWS_SHARED_CREDENTIALS_FILE=/dev/null",
		"TG_BACKEND_BOOTSTRAP=false",
		"TF_CLI_ARGS_init=-lock=false",
	}
}

// stateEnv returns env with the AWS settings of a state-read command.
// stateEnv sets AWS_PROFILE to profile.
// stateEnv uses the AWS config file and the credentials file of the Swale process.
// When the Swale process does not set a file or sets it to empty text, the AWS default file under HOME applies.
// stateEnv does not copy an AWS access key, a session token, or another AWS variable.
func stateEnv(env []string, profile string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if key == "AWS_CONFIG_FILE" || key == "AWS_SHARED_CREDENTIALS_FILE" {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "AWS_PROFILE="+profile)
	for _, key := range []string{"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE"} {
		if value := os.Getenv(key); value != "" {
			out = append(out, key+"="+value)
		}
	}
	return out
}
