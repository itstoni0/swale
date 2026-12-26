package managed

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// These errors tell why Swale could not read a backend block or a cloud block.
var (
	errBlockSyntax  = errors.New("Swale cannot read the block")
	errBlockLiteral = errors.New("the value is not a plain literal, and Swale does not evaluate an expression")
	errManyBackends = errors.New("the directory has more than one backend block or cloud block")
)

// These expressions find the backend blocks and the cloud blocks of a directory.
// A block starts on its own line, because HCL needs a new line before a nested block.
var (
	terraformBlock = regexp.MustCompile(`(?m)^[ \t]*terraform[ \t]*\{`)
	backendBlock   = regexp.MustCompile(`(?m)^[ \t]*(?:(cloud)|backend(?:[ \t]+"?|")([A-Za-z0-9_-]+)"?)[ \t]*\{`)
)

// These expressions read the settings in a block.
// blockEnd makes sure that a literal is the full value, so that Swale does not read a part of an expression.
var (
	blockSpace   = regexp.MustCompile(`^(?:\s|#[^\n]*|//[^\n]*|(?s:/\*.*?\*/))*`)
	blockSetting = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*)[ \t]*([={])[ \t]*`)
	blockLiteral = regexp.MustCompile(`^(?:"[^"\\\n]*"|true|false|-?[0-9]+)`)
	blockEnd     = regexp.MustCompile(`^[ \t]*(?:[\r\n}#]|//|/\*)`)
)

// backend is the backend block or the cloud block of one directory.
// kind is the type of the backend, or "cloud".
// settings holds the literal settings. A nested block is a map[string]any or a list of them.
// err tells why Swale could not read the settings.
type backend struct {
	kind     string
	settings map[string]any
	err      error
}

// partial tells that a backend block has no setting, so that Terragrunt or a command gives the settings.
// Terragrunt does not write the settings of a cloud block.
func (b backend) partial() bool {
	return b.kind != "cloud" && b.err == nil && len(b.settings) == 0
}

// hclBackends returns each backend in HCL text without comment lines.
func hclBackends(text string) []backend {
	var out []backend
	for _, start := range terraformBlock.FindAllStringIndex(text, -1) {
		body := text[start[1]:]
		depth := 1
		end := strings.IndexFunc(body, func(r rune) bool {
			switch r {
			case '{':
				depth++
			case '}':
				depth--
			}
			return depth == 0
		})
		if end < 0 {
			end = len(body)
		}
		for _, found := range backendBlock.FindAllStringSubmatchIndex(body[:end], -1) {
			b := backend{kind: "cloud"}
			if found[2] < 0 {
				b.kind = body[found[4]:found[5]]
			}
			b.settings, _, b.err = parseBlock(body[found[1]:])
			out = append(out, b)
		}
	}
	return out
}

// parseBlock reads the settings at the start of text, up to the brace that ends the block.
// parseBlock accepts only literal values and nested blocks without a label.
// parseBlock returns the text after the block.
// An error names the setting but not its value, because the value can be a credential.
func parseBlock(text string) (map[string]any, string, error) {
	settings := map[string]any{}
	for {
		text = text[len(blockSpace.FindString(text)):]
		if rest, ok := strings.CutPrefix(text, "}"); ok {
			return settings, rest, nil
		}
		found := blockSetting.FindStringSubmatch(text)
		if found == nil {
			return nil, "", errBlockSyntax
		}
		name := found[1]
		if _, ok := settings[name]; ok {
			return nil, "", fmt.Errorf("%w: the setting %s occurs more than one time", errBlockSyntax, name)
		}
		text = text[len(found[0]):]
		if found[2] == "{" {
			inner, rest, err := parseBlock(text)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", name, err)
			}
			settings[name], text = inner, rest
			continue
		}
		literal := blockLiteral.FindString(text)
		text = text[len(literal):]
		var value any
		// Each literal of the expression is also a JSON value.
		if json.Unmarshal([]byte(literal), &value) != nil || !blockEnd.MatchString(text) {
			return nil, "", fmt.Errorf("setting %s: %w", name, errBlockLiteral)
		}
		settings[name] = value
	}
}

// jsonBackends returns each backend in a Terraform JSON file.
func jsonBackends(data []byte) ([]backend, error) {
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return nil, errors.New("a Terraform JSON file is not valid")
	}
	var out []backend
	for _, block := range objects(doc["terraform"]) {
		if body, ok := block["cloud"]; ok {
			out = append(out, jsonBackend("cloud", body))
		}
		for _, kinds := range objects(block["backend"]) {
			for kind, body := range kinds {
				out = append(out, jsonBackend(kind, body))
			}
		}
	}
	return out, nil
}

// jsonBackend returns the backend with the settings in body.
func jsonBackend(kind string, body any) backend {
	bodies := objects(body)
	if len(bodies) != 1 {
		return backend{kind: kind, err: errBlockSyntax}
	}
	return backend{kind: kind, settings: bodies[0]}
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

// textSetting returns the text of one required setting.
// The text must match pattern and must not hold a template, because Terraform evaluates a template in JSON.
// An error does not hold the value.
func textSetting(settings map[string]any, name string, pattern *regexp.Regexp) (string, error) {
	value, ok := settings[name]
	if !ok {
		return "", fmt.Errorf("the block has no setting %s, and Swale does not guess it", name)
	}
	text, ok := value.(string)
	if ok && (strings.Contains(text, "${") || strings.Contains(text, "%{")) {
		return "", fmt.Errorf("setting %s: %w", name, errBlockLiteral)
	}
	if !ok || !pattern.MatchString(text) {
		return "", fmt.Errorf("the value of the setting %s is not valid", name)
	}
	return text, nil
}
