package intent

import (
	"errors"
	"slices"
	"strings"
	"unicode"
)

// ErrBadAddress tells that a text is not a Terraform address.
var ErrBadAddress = errors.New("not a full Terraform address: use the form that Terraform prints, for example module.data.aws_db_instance.main[0]")

// These are the kinds of an address.
const (
	KindModule   Kind = "module"
	KindResource Kind = "resource"
	KindData     Kind = "data"
	KindAction   Kind = "action"
	KindOutput   Kind = "output"
)

// keywords are the first words of an address that is not a managed resource.
var keywords = []string{"module", "data", "action", "output"}

// Kind tells what an address names.
type Kind string

// Address is one parsed Terraform address.
// Kind tells what the address names.
// Type is the resource type. It is empty for a module and an output.
type Address struct {
	Kind Kind
	Type string
	// parts holds the names of the address and one key for each module and each resource.
	// A key keeps its brackets. The key is empty when the address has no key.
	parts []string
}

// ParseAddress parses one address.
// The address has the form that Terraform prints.
// An output of the root module has the form output.name.
func ParseAddress(text string) (Address, error) {
	segments, ok := split(text)
	if !ok {
		return Address{}, ErrBadAddress
	}
	var a Address
	for len(segments) >= 2 && segments[0].is("module") {
		a.parts = append(a.parts, "module", segments[1].name, segments[1].key)
		segments = segments[2:]
	}
	a.Kind = KindResource
	switch {
	case len(segments) == 0:
		a.Kind = KindModule
		return a, nil
	case len(segments) == 2 && len(a.parts) == 0 && segments[0].is("output") && segments[1].key == "":
		a.Kind = KindOutput
		a.parts = []string{"output", segments[1].name}
		return a, nil
	case len(segments) == 3 && segments[0].is("data"):
		a.Kind = KindData
	case len(segments) == 3 && segments[0].is("action"):
		a.Kind = KindAction
	case len(segments) != 2 || slices.Contains(keywords, segments[0].name):
		return Address{}, ErrBadAddress
	}
	if len(segments) == 3 {
		a.parts = append(a.parts, segments[0].name)
		segments = segments[1:]
	}
	if segments[0].key != "" {
		return Address{}, ErrBadAddress
	}
	a.Type = segments[0].name
	a.parts = append(a.parts, a.Type, segments[1].name, segments[1].key)
	return a, nil
}

// Covers reports whether a protects b.
// An address covers itself.
// A module address covers each address in the module.
// An address without a key covers each instance of the module or the resource.
func (a Address) Covers(b Address) bool {
	if len(a.parts) == 0 || len(a.parts) > len(b.parts) {
		return false
	}
	// A name is never empty, so an empty part is a key that the address does not have.
	return slices.EqualFunc(a.parts, b.parts[:len(a.parts)], func(x, y string) bool {
		return x == y || x == "" && (y == "" || y[0] == '[')
	})
}

// Config returns the place of a managed resource in a configuration.
// It returns the names of the module calls and the resource address in the last module, with no keys.
func (a Address) Config() (modules []string, resource string) {
	parts := a.parts
	for len(parts) > 3 {
		modules = append(modules, parts[1])
		parts = parts[3:]
	}
	return modules, strings.Join(parts[:len(parts)-1], ".")
}

// segment is one name of an address with its key.
type segment struct{ name, key string }

// is reports whether s is the keyword name without a key.
func (s segment) is(name string) bool { return s == segment{name: name} }

// split cuts an address at each dot that is not in a key.
func split(text string) ([]segment, bool) {
	var out []segment
	for {
		end := strings.IndexFunc(text, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-'
		})
		if end < 0 {
			end = len(text)
		}
		if end == 0 {
			return nil, false
		}
		s := segment{name: text[:end]}
		text = text[end:]
		size := keySize(text)
		if size < 0 {
			return nil, false
		}
		s.key, text = text[:size], text[size:]
		out = append(out, s)
		if text == "" {
			return out, true
		}
		if text[0] != '.' {
			return nil, false
		}
		text = text[1:]
	}
}

// keySize returns the length of the key at the start of text.
// keySize returns 0 when text does not start with a key, and -1 when the key is not valid.
// A key is a number or a quoted string. A backslash escapes the next character of the string.
func keySize(text string) int {
	if !strings.HasPrefix(text, "[") {
		return 0
	}
	if !strings.HasPrefix(text, `["`) {
		digits := strings.IndexFunc(text[1:], func(r rune) bool { return r < '0' || r > '9' })
		if digits < 1 || text[1+digits] != ']' {
			return -1
		}
		return digits + 2
	}
	for i := 2; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			if strings.HasPrefix(text[i:], `"]`) {
				return i + 2
			}
			return -1
		}
	}
	return -1
}
