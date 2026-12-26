package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// stateName is the name of a local state file.
// Terraform uses this name in the root and in terraform.tfstate.d/WORKSPACE.
const stateName = "terraform.tfstate"

// These errors tell why Mark could not read the state of a plain Terraform root.
var (
	errStatePath    = errors.New("the local state path leaves the repository")
	errStateFormat  = errors.New("the file is not a Terraform state of version 4")
	errStateMissing = errors.New("no local state file exists")
)

// These expressions find the other parts of a Terraform root.
var (
	comment       = regexp.MustCompile(`(?ms)^[ \t]*(?:#[^\n]*|//[^\n]*|/\*.*?\*/)`)
	providerBlock = regexp.MustCompile(`(?m)^[ \t]*provider(?:[ \t]+"?|")[A-Za-z0-9_-]+"?[ \t]*\{`)
)

// rootState is the state of one plain Terraform root.
// root is the path of the root relative to the repository, with slashes.
// remote is the backend of a remote state. It is nil when the state is local.
// file is the local state file. It is empty when the state is remote or when err tells why there is none.
type rootState struct {
	root   string
	file   string
	remote *backend
	err    error
}

// findStates returns the state of each plain Terraform root under repo.
// units holds the Terragrunt unit directories, and findStates does not read them.
//
// A directory is a plain root when one of these is true:
//   - It holds a file with the name terraform.tfstate.
//   - It has a backend block with settings or a cloud block.
//   - The repository has no Terragrunt unit, and the directory has a backend block or a provider block.
//   - The repository has no Terragrunt unit, and the directory is repo and has Terraform code.
//
// A Terraform module for Terragrunt can have a provider block or an empty backend block.
// Thus the last two rules do not apply to a repository with a unit.
func findStates(repo string, units []string) ([]rootState, error) {
	var out []rootState
	err := filepath.WalkDir(repo, func(dir string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if dir != repo && skipNames[d.Name()] {
			return fs.SkipDir
		}
		if slices.Contains(units, dir) {
			return nil
		}
		state, found, err := stateOf(repo, dir, len(units) == 0)
		if found {
			state.root = relUnit(repo, dir)
			out = append(out, state)
		}
		return err
	})
	return out, err
}

// stateOf returns the state of dir and reports whether dir is a plain Terraform root.
// plain tells that the repository has no Terragrunt unit.
func stateOf(repo, dir string, plain bool) (rootState, bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return rootState{}, false, err
	}
	var code strings.Builder
	var found []backend
	hasCode, hasState := false, false
	for _, entry := range entries {
		name := entry.Name()
		hasState = hasState || name == stateName
		isJSON := strings.HasSuffix(name, ".tf.json") || strings.HasSuffix(name, ".tofu.json")
		if entry.IsDir() || !isJSON && !strings.HasSuffix(name, ".tf") && !strings.HasSuffix(name, ".tofu") {
			continue
		}
		hasCode = true
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return rootState{}, false, err
		}
		if !isJSON {
			code.Write(comment.ReplaceAll(data, nil))
			code.WriteByte('\n')
			continue
		}
		blocks, err := jsonBackends(data)
		if err != nil {
			return rootState{err: err}, plain, nil
		}
		found = append(found, blocks...)
	}
	found = append(found, hclBackends(code.String())...)

	file := filepath.Join(dir, stateName)
	switch len(found) {
	case 0:
		root := hasState || plain && hasCode && (dir == repo || providerBlock.MatchString(code.String()))
		return rootState{file: file}, root, nil
	case 1:
	default:
		return rootState{err: errManyBackends}, true, nil
	}
	block := found[0]
	switch {
	case block.partial() && !plain && !hasState:
		return rootState{}, false, nil
	case block.kind != "local":
		return rootState{remote: &block}, true, nil
	case block.err != nil:
		return rootState{err: fmt.Errorf("backend local: %w", block.err)}, true, nil
	}
	if path, ok := block.settings["path"].(string); ok {
		file = filepath.Join(dir, path)
		if filepath.IsAbs(path) || !strings.HasPrefix(file, repo+string(filepath.Separator)) {
			return rootState{err: errStatePath}, true, nil
		}
	}
	return rootState{file: file}, true, nil
}

// stateFile is a Terraform state file of version 4.
type stateFile struct {
	Version   int `json:"version"`
	Resources *[]struct {
		Mode      string `json:"mode"`
		Type      string `json:"type"`
		Instances []struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"instances"`
	} `json:"resources"`
}

// read adds the identity of each managed resource in the state to known.
// remote gives the settings that permit the read of a remote state.
func (s rootState) read(ctx context.Context, remote Remote, known map[string]struct{}) error {
	if s.err != nil {
		return s.err
	}
	if s.remote != nil {
		states, err := remote.read(ctx, *s.remote)
		for _, data := range states {
			err = errors.Join(err, addState(known, data))
		}
		if err != nil {
			return fmt.Errorf("backend %s: %w", s.remote.kind, err)
		}
		return nil
	}
	data, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return errStateMissing
	}
	if err != nil {
		return err
	}
	return addState(known, data)
}

// addState adds the identity of each managed resource in the state file data to known.
// No error holds a part of the state, because state can hold a secret.
func addState(known map[string]struct{}, data []byte) error {
	// An encrypted state of OpenTofu has no resources field.
	var state stateFile
	if json.Unmarshal(data, &state) != nil || state.Version != 4 || state.Resources == nil {
		return errStateFormat
	}
	ids := map[string]struct{}{}
	for _, res := range *state.Resources {
		if res.Mode != "managed" {
			continue
		}
		for _, instance := range res.Instances {
			// A state from an old provider can hold the attributes in a different field.
			if instance.Attributes == nil {
				return errStateFormat
			}
			addResource(ids, res.Type, instance.Attributes)
		}
	}
	for id := range ids {
		known[id] = struct{}{}
	}
	return nil
}
