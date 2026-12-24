package managed

import (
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
	errRemoteState  = errors.New("the state is remote, and Swale reads only the local state of a plain Terraform root")
	errStatePath    = errors.New("the local state path leaves the repository")
	errStateFormat  = errors.New("the file is not a Terraform state of version 4")
	errStateMissing = errors.New("no local state file exists")
)

// These expressions find the blocks that make a directory a Terraform root.
// A block starts on its own line, because HCL needs a new line before a nested block.
var (
	comment        = regexp.MustCompile(`(?ms)^[ \t]*(?:#[^\n]*|//[^\n]*|/\*.*?\*/)`)
	lineEnd        = regexp.MustCompile(`(?:#|//)[^\n]*`)
	terraformBlock = regexp.MustCompile(`(?m)^[ \t]*terraform[ \t]*\{`)
	backendBlock   = regexp.MustCompile(`(?m)^[ \t]*backend(?:[ \t]+"?|")([A-Za-z0-9_-]+)"?[ \t]*\{([^}]*)\}`)
	cloudBlock     = regexp.MustCompile(`(?m)^[ \t]*cloud[ \t]*\{`)
	providerBlock  = regexp.MustCompile(`(?m)^[ \t]*provider(?:[ \t]+"?|")[A-Za-z0-9_-]+"?[ \t]*\{`)
	localPath      = regexp.MustCompile(`(?m)^[ \t]*path[ \t]*=[ \t]*"([^"]*)"`)
)

// backend is the backend or the cloud block of one directory.
// partial tells that the block has no setting, so that Terragrunt or a command gives the settings.
// path is the path of a local state file. It is empty when the block does not set it.
type backend struct {
	kind    string
	partial bool
	path    string
}

// hclBackend returns the backend in HCL text without comment lines, or nil.
func hclBackend(text string) *backend {
	for _, start := range terraformBlock.FindAllStringIndex(text, -1) {
		block := text[start[1]:]
		depth := 1
		end := strings.IndexFunc(block, func(r rune) bool {
			switch r {
			case '{':
				depth++
			case '}':
				depth--
			}
			return depth == 0
		})
		if end >= 0 {
			block = block[:end]
		}
		if cloudBlock.MatchString(block) {
			return &backend{kind: "cloud"}
		}
		if found := backendBlock.FindStringSubmatch(block); found != nil {
			out := &backend{kind: found[1], partial: strings.TrimSpace(lineEnd.ReplaceAllString(found[2], "")) == ""}
			if path := localPath.FindStringSubmatch(found[2]); path != nil {
				out.path = path[1]
			}
			return out
		}
	}
	return nil
}

// jsonBackend returns the backend in a Terraform JSON file, or nil.
func jsonBackend(data []byte) (*backend, error) {
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return nil, errors.New("a Terraform JSON file is not valid")
	}
	for _, block := range objects(doc["terraform"]) {
		if _, ok := block["cloud"]; ok {
			return &backend{kind: "cloud"}, nil
		}
		for _, kinds := range objects(block["backend"]) {
			for kind, body := range kinds {
				out := &backend{kind: kind, partial: true}
				for _, settings := range objects(body) {
					out.partial = len(settings) == 0
					out.path, _ = settings["path"].(string)
				}
				return out, nil
			}
		}
	}
	return nil, nil
}

// objects returns the JSON objects in value.
// Terraform JSON accepts one object or a list of objects for a block.
func objects(value any) []map[string]any {
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	var out []map[string]any
	for _, item := range list {
		if object, ok := item.(map[string]any); ok {
			out = append(out, object)
		}
	}
	return out
}

// rootState is the state of one plain Terraform root.
// root is the path of the root relative to the repository, with slashes.
// file is the state file. It is empty when err tells why there is none.
type rootState struct {
	root string
	file string
	err  error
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
	var found *backend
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
		block, err := jsonBackend(data)
		if err != nil {
			return rootState{err: err}, plain, nil
		}
		if block != nil {
			found = block
		}
	}
	if block := hclBackend(code.String()); block != nil {
		found = block
	}

	file := filepath.Join(dir, stateName)
	switch {
	case found == nil:
		root := hasState || plain && hasCode && (dir == repo || providerBlock.MatchString(code.String()))
		return rootState{file: file}, root, nil
	case found.partial && !plain && !hasState:
		return rootState{}, false, nil
	case found.kind != "local":
		return rootState{err: fmt.Errorf("%w: backend %s", errRemoteState, found.kind)}, true, nil
	case found.path != "":
		file = filepath.Join(dir, found.path)
		if filepath.IsAbs(found.path) || !strings.HasPrefix(file, repo+string(filepath.Separator)) {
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
// No error holds a part of the state, because state can hold a secret.
func (s rootState) read(known map[string]struct{}) error {
	if s.err != nil {
		return s.err
	}
	data, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return errStateMissing
	}
	if err != nil {
		return err
	}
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
