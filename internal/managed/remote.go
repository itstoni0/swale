package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// These errors tell why Swale refused to read a remote state.
var (
	// ErrInvalidHost reports that the state host is not a host name in lowercase.
	ErrInvalidHost = errors.New("state host name is not valid")

	// ErrNoToken reports that the environment has no token for the state host.
	ErrNoToken = errors.New("the state host has no token")

	errKind          = errors.New("Swale reads only the remote state of an s3 backend or a cloud block")
	errNoProfile     = errors.New("remote state was not read: no -state-profile was given")
	errNoRemoteState = errors.New("the backend has no state")
	errNoHost        = errors.New("remote state was not read: no -state-host was given")
)

// defaultHost is the host of a cloud block without a hostname setting.
const defaultHost = "app.terraform.io"

// These expressions check each value that goes from the repository to Terraform.
// A Region is a part of a host name, so only the form of an AWS Region is valid.
var (
	hostName   = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	cloudName  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionName = regexp.MustCompile(`^[a-z]{2,}(-[a-z]+)+-[0-9]+$`)
	objectKey  = regexp.MustCompile(`^[^\x00-\x1f\x7f]+$`)
)

// s3Unused are the settings of an s3 backend that do not change which object Swale reads.
// Swale accepts them and does not give them to Terraform.
// Without a lock setting, Terraform cannot lock the state.
// Swale refuses each setting that is not in this list and that it does not read.
var s3Unused = []string{
	"acl", "dynamodb_table", "encrypt", "force_path_style", "kms_key_id",
	"skip_credentials_validation", "skip_metadata_api_check", "skip_region_validation",
	"skip_requesting_account_id", "skip_s3_checksum", "use_lockfile", "use_path_style",
}

// initArgs are the arguments of the only `terraform init` that Swale runs.
// The plugins directory is empty, so that Terraform cannot install a provider that the state names.
var initArgs = []string{"init", "-no-color", "-get=false", "-plugin-dir=plugins"}

// Remote holds the settings that permit the read of the remote state of a plain Terraform root.
// The zero value permits no read.
type Remote struct {
	// Profile is the AWS profile that reads the state of an s3 backend.
	Profile string

	// Host is the host of HCP Terraform or Terraform Enterprise that can get its token.
	// The token is in the environment variable that TokenVariable gives.
	Host string

	// Transport makes the calls to Host. The default is http.DefaultTransport.
	Transport http.RoundTripper
}

// TokenVariable returns the environment variable that holds the token for host.
// Terraform uses the same name.
func TokenVariable(host string) string {
	return "TF_TOKEN_" + strings.NewReplacer("-", "__", ".", "_").Replace(host)
}

// CheckHost returns an error when host is not a valid host name or has no token in the environment.
// An empty host is valid and means that Swale does not read the state of a cloud block.
func CheckHost(host string) error {
	if host == "" {
		return nil
	}
	if !hostName.MatchString(host) {
		return fmt.Errorf("%w: %q", ErrInvalidHost, host)
	}
	if name := TokenVariable(host); os.Getenv(name) == "" {
		return fmt.Errorf("%w: set the environment variable %s", ErrNoToken, name)
	}
	return nil
}

// read returns each state of the backend b.
// An s3 backend has one state for each workspace.
// Terraform gets a new configuration with only checked values, and it does not get a file of the repository.
func (r Remote) read(ctx context.Context, b backend) ([][]byte, error) {
	switch {
	case b.kind != "s3" && b.kind != "cloud":
		return nil, errKind
	case b.err != nil:
		return nil, b.err
	case b.kind == "s3":
		return r.readS3(ctx, b.settings)
	}
	return r.readCloud(ctx, b.settings)
}

// readS3 returns the state of each workspace of an s3 backend.
func (r Remote) readS3(ctx context.Context, settings map[string]any) ([][]byte, error) {
	config := map[string]any{
		// These two settings stop calls to STS and IAM. The state read does not need them.
		"skip_credentials_validation": true,
		"skip_requesting_account_id":  true,
		"workspace_key_prefix":        "env:",
	}
	patterns := map[string]*regexp.Regexp{"bucket": bucketName, "key": objectKey, "region": regionName}
	if _, ok := settings["workspace_key_prefix"]; ok {
		patterns["workspace_key_prefix"] = objectKey
	}
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		if patterns[name] == nil && !slices.Contains(s3Unused, name) {
			return nil, fmt.Errorf("Swale does not accept the setting %s", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(patterns)) {
		text, err := textSetting(settings, name, patterns[name])
		if err != nil {
			return nil, err
		}
		config[name] = text
	}
	if r.Profile == "" {
		return nil, errNoProfile
	}
	run := ExecRunner{StateProfile: r.Profile}
	block := map[string]any{"backend": map[string]any{"s3": config}}
	list, err := terraform(ctx, run, block, "workspace", "list")
	if err != nil {
		return nil, err
	}

	key, prefix := config["key"].(string), config["workspace_key_prefix"].(string)
	// Terraform hides a refused list call when the prefix is "env:", and it then gives only the default workspace.
	// With a different prefix, Terraform reports the error. This prefix is below the real prefix.
	config["workspace_key_prefix"] = prefix + "/swale"
	var states [][]byte
	names := strings.Split(strings.TrimSpace(string(list)), "\n")
	for _, name := range names {
		name = strings.TrimSpace(strings.TrimPrefix(name, "*"))
		// Terraform writes an empty state when it selects a workspace that does not exist.
		// Thus Swale reads the object of each workspace as the default workspace of its own configuration.
		config["key"] = key
		if name != "default" {
			config["key"] = path.Join(prefix, name, key)
		}
		state, err := pull(ctx, run, block)
		// The default workspace always exists in the list, also when it has no state.
		if errors.Is(err, errNoRemoteState) && name == "default" && len(names) > 1 {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("workspace %s: %w", name, err)
		}
		states = append(states, state)
	}
	return states, nil
}

// readCloud returns the state of the workspace that a cloud block names.
func (r Remote) readCloud(ctx context.Context, settings map[string]any) ([][]byte, error) {
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		if !slices.Contains([]string{"hostname", "organization", "workspaces"}, name) {
			return nil, fmt.Errorf("Swale does not accept the setting %s", name)
		}
	}
	organization, err := textSetting(settings, "organization", cloudName)
	if err != nil {
		return nil, err
	}
	workspaces := objects(settings["workspaces"])
	if len(workspaces) != 1 {
		return nil, errors.New("the cloud block does not have one workspaces block")
	}
	for name := range workspaces[0] {
		// A workspace name is unique in its organization, so the project does not change the state that Swale reads.
		if name != "name" && name != "project" {
			return nil, errors.New("Swale reads only a workspaces block with a name")
		}
	}
	workspace, err := textSetting(workspaces[0], "name", cloudName)
	if err != nil {
		return nil, err
	}
	host := defaultHost
	if _, ok := settings["hostname"]; ok {
		if host, err = textSetting(settings, "hostname", hostName); err != nil {
			return nil, err
		}
	}
	if r.Host == "" {
		return nil, errNoHost
	}
	if host != r.Host {
		return nil, fmt.Errorf("the cloud block names the host %s, and -state-host permits only %s", host, r.Host)
	}
	if err := CheckHost(host); err != nil {
		return nil, err
	}

	gate := &gateway{host: host, transport: r.Transport}
	address, stop, err := gate.open()
	var state []byte
	if err == nil {
		defer stop()
		run := ExecRunner{cloudHost: host, cloudAddress: address}
		state, err = pull(ctx, run, map[string]any{"cloud": map[string]any{
			"hostname":     host,
			"organization": organization,
			"workspaces":   map[string]any{"name": workspace},
		}})
	}
	if failure := gate.failure.Load(); err != nil && failure != nil {
		err = *failure
	}
	if err != nil {
		return nil, fmt.Errorf("workspace %s of the organization %s: %w", workspace, organization, err)
	}
	return [][]byte{state}, nil
}

// pull returns the state of the backend or the cloud block in block.
// Terraform gives an empty state with no lineage when no state exists.
func pull(ctx context.Context, run ExecRunner, block map[string]any) ([]byte, error) {
	out, err := terraform(ctx, run, block, "state", "pull")
	if err != nil {
		return nil, err
	}
	var state struct{ Lineage *string }
	if len(bytes.TrimSpace(out)) == 0 || json.Unmarshal(out, &state) == nil && state.Lineage != nil && *state.Lineage == "" {
		return nil, errNoRemoteState
	}
	return out, nil
}

// terraform runs `terraform init` and then one read command in a new directory.
// The directory holds only a configuration with block and an empty directory for plugins.
// terraform removes the directory after the command.
//
// `terraform init` fails when the state names a provider, because Terraform cannot install it.
// Terraform configures the backend before that, and the read command needs only the backend.
// The read command fails when the backend is not ready, and the error is then the error of `terraform init`.
func terraform(ctx context.Context, run ExecRunner, block map[string]any, args ...string) (out []byte, err error) {
	dir, err := os.MkdirTemp("", "swale-state-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	// The block holds only text and maps, so Marshal cannot fail.
	config, _ := json.Marshal(map[string]any{"terraform": block})
	err = errors.Join(
		os.WriteFile(filepath.Join(dir, "main.tf.json"), config, 0o600),
		os.Mkdir(filepath.Join(dir, "plugins"), 0o700),
	)
	if err == nil && run.cloudHost != "" {
		run.cloudConfig = filepath.Join(dir, "cli.tfrc")
		err = os.WriteFile(run.cloudConfig, fmt.Appendf(nil, "host %q {\n  services = {\n    \"tfe.v2\" = %q\n  }\n}\n", run.cloudHost, run.cloudAddress), 0o600)
	}
	if err == nil {
		_, initErr := run.Run(ctx, dir, "terraform", initArgs...)
		out, err = run.Run(ctx, dir, "terraform", args...)
		if err != nil && initErr != nil {
			err = initErr
		}
	}
	return out, err
}

// gateway passes the API calls of Terraform to host, and it passes only GET.
// Terraform creates a workspace that does not exist, also for `terraform state pull`.
// The token can usually write, so a check before the read is not sufficient.
// failure is the first call that did not get an answer from host.
type gateway struct {
	host      string
	transport http.RoundTripper
	failure   atomic.Pointer[error]
}

// open starts the gateway on a free loopback port.
// open returns the address of the API and a function that stops the gateway.
// The gateway holds no token. It passes the header that Terraform sends.
func (g *gateway) open() (address string, stop func() error, err error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		server := &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = server.Serve(listener) }()
		address, stop = "http://"+listener.Addr().String()+"/api/v2/", server.Close
	}
	return address, stop, err
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		g.fail(w, errors.New("the workspace does not exist or the token cannot read it, and Swale does not create a workspace"))
		return
	}
	(&httputil.ReverseProxy{
		Transport: g.transport,
		ErrorLog:  log.New(io.Discard, "", 0),
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "https", Host: g.host})
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			g.fail(w, fmt.Errorf("the state host did not answer: %w", err))
		},
	}).ServeHTTP(w, req)
}

// fail records err and refuses the call.
// Terraform makes a call again after a status of 500 or more, so the status is 403.
func (g *gateway) fail(w http.ResponseWriter, err error) {
	g.failure.CompareAndSwap(nil, &err)
	w.WriteHeader(http.StatusForbidden)
}
