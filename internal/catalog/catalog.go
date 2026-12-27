// Package catalog maps an inventory resource type to a catalog module.
//
// A mapping stores a module source, an exact version, the module inputs, and the resource address.
// The import step needs that address.
// A mapping does not store module source code.
//
// The built-in mappings are Go values.
// A Go value is data.
// A user adds a mapping with the same Entry values.
// The package does not read a file and does not add a dependency.
package catalog

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// These are the built-in catalog names.
const (
	NamePublic    = "terraform-aws-modules"
	NameGruntwork = "gruntwork"
)

// These errors tell why Validate or Merge refused a mapping.
var (
	ErrNoName          = errors.New("catalog has no name")
	ErrEmptyType       = errors.New("resource type is empty")
	ErrNoVersion       = errors.New("module entry has no version pin")
	ErrVersionRange    = errors.New("module version is not an exact pin")
	ErrBadSource       = errors.New("module source is not a git source URL")
	ErrNoAddress       = errors.New("entry has no resource address")
	ErrBadAddress      = errors.New("resource address is not valid")
	ErrNoReason        = errors.New("entry has no reason")
	ErrReason          = errors.New("module entry with an address has a reason")
	ErrRawField        = errors.New("raw entry has a module field")
	ErrSourceOnlyInput = errors.New("source entry with no address has an input")
	ErrBadInput        = errors.New("module input is not valid")
	ErrDuplicateInput  = errors.New("module input is duplicated")
	ErrBadChild        = errors.New("child resource is not valid")
)

// exactVersion matches one exact version.
// A leading v is allowed for a git tag.
// A range, a wildcard, and a pre-release are not a match.
var exactVersion = regexp.MustCompile(`^v?(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)$`)

// exactAddress matches one resource address.
// The address may end with the count index [0].
var exactAddress = regexp.MustCompile(`^aws_[a-z0-9_]+(?:\.[a-z0-9_]+)+(?:\[0\])?$`)

// attributeFrom matches one inventory attribute name.
var attributeFrom = regexp.MustCompile(`^attribute:[a-z][a-z0-9_]*$`)

// indexFrom matches a numbered attribute list.
// index:<name> matches <name>_1 and <name>_2.
// index:<name>:<suffix> matches <name>_1_<suffix> and <name>_2_<suffix>.
var indexFrom = regexp.MustCompile(`^index:[a-z][a-z0-9_]*(?::[a-z][a-z0-9_]*)?$`)

// linkFrom matches one inventory link.
// The form is link:<relation>:<resource type>.
var linkFrom = regexp.MustCompile(`^link:[a-z][a-z0-9_]*:aws_[a-z0-9_]+$`)

// inputName matches one module input name.
var inputName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// These are the HCL types of a module input.
const (
	TypeString = "string"
	TypeBool   = "bool"
	TypeNumber = "number"
	TypeList   = "list"
	TypeMap    = "map"
)

// These names are the conversions from inventory text to an HCL type.
const (
	ConvertBool         = "bool"
	ConvertNumber       = "number"
	ConvertStringMap    = "string_map"
	ConvertS3Versioning = "s3_versioning"
	ConvertJSONList     = "json_list"
	ConvertALBInternal  = "alb_internal"
	ConvertEnabled      = "enabled_disabled"
	ConvertECSName      = "ecs_service_name"
	ConvertECSCluster   = "ecs_cluster_arn"
	ConvertBindings     = "ecs_load_balancers"
	ConvertIndexMap     = "index_map"
	ConvertIndexList    = "index_list"
	ConvertLinkList     = "link_list"

	// ConvertNameTagMap is string_map with one change.
	// When the resource has no Name tag, the map sets Name to null.
	// A module that merges { Name = var.name } into the tags then adds no Name tag.
	ConvertNameTagMap = "name_tag_map"
)

// These names are the ECS cluster conversions.
// Each one reads a JSON or text value that ECS discovery stores.
const (
	ConvertECSInsights = "ecs_container_insights"
	ConvertECSConfig   = "ecs_cluster_configuration"
	ConvertECSStrategy = "ecs_capacity_provider_strategy"
	// ConvertECSTaskRevision reads a task definition ARN and gives family:revision.
	ConvertECSTaskRevision = "ecs_task_revision"
)

// Mapping is one catalog.
// Entries is keyed by the inventory resource type.
type Mapping struct {
	Name    string
	Entries map[string]Entry
}

// Entry is the catalog reference for one resource type.
type Entry struct {
	// Source is the module source URL.
	// Source is empty when the entry uses the raw provider resource.
	Source string
	// Version is an exact pin.
	// Version is empty when the entry uses the raw provider resource.
	Version string
	// Address is the resource address.
	// For a module, Address is the address inside the module.
	// For a raw provider resource, Address gives the resource type and the optional count index.
	// The generated root uses a different resource name, because two resources in one root need different names.
	// Address is empty when the entry only stores a module source.
	Address string
	// Inputs maps inventory values to module input names.
	Inputs []Input
	// Reason tells why the entry uses a raw provider resource.
	// Reason also tells why a module entry has no address.
	Reason string
	// Children lists the other resources that the module creates from the unit inputs.
	// Only a module entry with an address has children.
	Children []Child
}

// Child is one more resource that the module creates in the same unit.
// A unit imports a child that exists, so that the plan does not create it again.
// A unit does not import a child that does not exist.
// The import ID of a child is the import ID of the resource.
type Child struct {
	// Address is the child resource address inside the module.
	Address string
	// When is attribute:<name>.
	// Discovery stores this attribute only when the child resource exists.
	// The child exists when the attribute is present and not empty.
	// An empty When means that the module always creates the child, so the unit always imports it.
	When string
	// Switch is the bool module input that turns the child on or off.
	// The unit sets Switch to true when the child exists and to false when it does not exist.
	// Switch is empty when the module creates the child only from an input that the unit leaves out when the child does not exist.
	// A child with an empty When has no Switch.
	Switch string
}

// Input maps one inventory value to one module input.
// A constant input sets Literal and leaves From empty.
type Input struct {
	// From names the inventory value.
	// id, arn, region, account, and tags are resource fields.
	// attribute:<name> is one attribute.
	// index:<name> is the numbered list <name>_1, <name>_2, and so on.
	// index:<name>:<suffix> is the numbered list <name>_1_<suffix>, <name>_2_<suffix>, and so on.
	// link:<relation>:<type> is the target ID of each matching link.
	// From is empty when Literal is set.
	From string
	// To is the module input name.
	To string
	// Type is the HCL type of the module input.
	// Type is string, bool, number, list, or map.
	// An empty Type means string.
	Type string
	// Convert names the conversion from inventory text to Type.
	// Convert is empty when the text is copied as a string.
	// Convert is empty when Literal is set.
	Convert string
	// Literal is the HCL literal for a constant input.
	// Literal is true or false.
	// Literal is empty when From is set.
	Literal string
}

// Lookup returns a copy of the entry for resourceType.
func (m Mapping) Lookup(resourceType string) (Entry, bool) {
	entry, ok := m.Entries[resourceType]
	if !ok {
		return Entry{}, false
	}
	return cloneEntry(entry), true
}

// Validate checks the catalog rules.
// A module entry needs an exact version pin.
// A range is not a pin.
// A raw entry needs an address and a reason.
// A module entry that only stores a source needs a reason and no address.
func Validate(m Mapping) error {
	if strings.TrimSpace(m.Name) == "" {
		return wrap("", ErrNoName)
	}
	types := slices.Sorted(maps.Keys(m.Entries))
	for _, resourceType := range types {
		if err := validateEntry(resourceType, m.Entries[resourceType]); err != nil {
			return err
		}
	}
	return nil
}

// Merge returns a new mapping.
// The result keeps the base name.
// A user entry replaces an entry with the same resource type.
// A user entry with a new resource type is added.
// Merge does not change base or user.
func Merge(base, user Mapping) (Mapping, error) {
	out := clone(base)
	if len(user.Entries) == 0 {
		if err := Validate(out); err != nil {
			return Mapping{}, err
		}
		return out, nil
	}
	if out.Entries == nil {
		out.Entries = make(map[string]Entry, len(user.Entries))
	}
	for resourceType, entry := range user.Entries {
		out.Entries[resourceType] = cloneEntry(entry)
	}
	if err := Validate(out); err != nil {
		return Mapping{}, err
	}
	return out, nil
}

func validateEntry(resourceType string, entry Entry) error {
	if strings.TrimSpace(resourceType) == "" {
		return wrap("", ErrEmptyType)
	}
	if strings.TrimSpace(entry.Source) == "" {
		if entry.Source != "" {
			return wrap(resourceType, ErrBadSource)
		}
		return validateRaw(resourceType, entry)
	}
	return validateModule(resourceType, entry)
}

func validateRaw(resourceType string, entry Entry) error {
	if entry.Version != "" || len(entry.Children) != 0 {
		return wrap(resourceType, ErrRawField)
	}
	if err := validateInputs(resourceType, entry.Inputs); err != nil {
		return err
	}
	if strings.TrimSpace(entry.Reason) == "" {
		return wrap(resourceType, ErrNoReason)
	}
	if err := validateAddress(resourceType, entry.Address); err != nil {
		return err
	}
	return nil
}

func validateModule(resourceType string, entry Entry) error {
	if !validSource(entry.Source) {
		return wrap(resourceType, ErrBadSource)
	}
	if entry.Version == "" {
		return wrap(resourceType, ErrNoVersion)
	}
	if !exactVersion.MatchString(entry.Version) {
		return wrap(resourceType, ErrVersionRange)
	}
	if entry.Address == "" {
		if strings.TrimSpace(entry.Reason) == "" {
			return wrap(resourceType, ErrNoReason)
		}
		if len(entry.Inputs) != 0 {
			return wrap(resourceType, ErrSourceOnlyInput)
		}
		if len(entry.Children) != 0 {
			return wrap(resourceType, ErrBadChild)
		}
		return nil
	}
	if entry.Reason != "" {
		return wrap(resourceType, ErrReason)
	}
	if err := validateAddress(resourceType, entry.Address); err != nil {
		return err
	}
	if err := validateInputs(resourceType, entry.Inputs); err != nil {
		return err
	}
	return validateChildren(resourceType, entry)
}

// validWhen reports whether the When and Switch fields of a child agree.
func validWhen(child Child) bool {
	if child.When == "" {
		return child.Switch == ""
	}
	return attributeFrom.MatchString(child.When)
}

// validateChildren checks the child resources of a module entry.
// Each child address is unique and is not the entry address.
// Each switch is unique and is not the name of an input.
func validateChildren(resourceType string, entry Entry) error {
	addresses := map[string]struct{}{entry.Address: {}}
	switches := make(map[string]struct{}, len(entry.Inputs)+len(entry.Children))
	for _, input := range entry.Inputs {
		switches[input.To] = struct{}{}
	}
	for i, child := range entry.Children {
		if !exactAddress.MatchString(child.Address) || !validWhen(child) {
			return wrap(resourceType, fmt.Errorf("child %d: %w", i, ErrBadChild))
		}
		if _, ok := addresses[child.Address]; ok {
			return wrap(resourceType, fmt.Errorf("child %d: %w", i, ErrBadChild))
		}
		addresses[child.Address] = struct{}{}
		if child.Switch == "" {
			continue
		}
		if !inputName.MatchString(child.Switch) {
			return wrap(resourceType, fmt.Errorf("child %d: %w", i, ErrBadChild))
		}
		if _, ok := switches[child.Switch]; ok {
			return wrap(resourceType, fmt.Errorf("child %d: %w", i, ErrDuplicateInput))
		}
		switches[child.Switch] = struct{}{}
	}
	return nil
}

func validateAddress(resourceType, address string) error {
	if address == "" {
		return wrap(resourceType, ErrNoAddress)
	}
	if !strings.HasPrefix(address, resourceType+".") {
		return wrap(resourceType, ErrBadAddress)
	}
	if !exactAddress.MatchString(address) {
		return wrap(resourceType, ErrBadAddress)
	}
	return nil
}

func validateInputs(resourceType string, inputs []Input) error {
	seenFrom := make(map[string]struct{}, len(inputs))
	seenTo := make(map[string]struct{}, len(inputs))
	for i, input := range inputs {
		if err := validateInput(input); err != nil {
			return wrap(resourceType, fmt.Errorf("input %d: %w", i, err))
		}
		if input.From != "" {
			if _, ok := seenFrom[input.From]; ok {
				return wrap(resourceType, fmt.Errorf("input %d: %w", i, ErrDuplicateInput))
			}
			seenFrom[input.From] = struct{}{}
		}
		if _, ok := seenTo[input.To]; ok {
			return wrap(resourceType, fmt.Errorf("input %d: %w", i, ErrDuplicateInput))
		}
		seenTo[input.To] = struct{}{}
	}
	return nil
}

func validateInput(input Input) error {
	if !inputName.MatchString(input.To) {
		return ErrBadInput
	}
	if input.Literal != "" {
		if input.From != "" || input.Convert != "" || input.Type != TypeBool {
			return ErrBadInput
		}
		if input.Literal != "true" && input.Literal != "false" {
			return ErrBadInput
		}
		return nil
	}
	if !validFrom(input.From) {
		return ErrBadInput
	}
	if !validType(input.Type) {
		return ErrBadInput
	}
	if !convertMatches(input) {
		return ErrBadInput
	}
	return nil
}

func validType(typ string) bool {
	switch typ {
	case "", TypeString, TypeBool, TypeNumber, TypeList, TypeMap:
		return true
	default:
		return false
	}
}

func convertMatches(input Input) bool {
	typ := input.Type
	if typ == "" {
		typ = TypeString
	}
	switch input.Convert {
	case "":
		if typ != TypeString {
			return false
		}
		if input.From == "tags" || indexFrom.MatchString(input.From) {
			return false
		}
		return true
	case ConvertBool:
		return typ == TypeBool && attributeFrom.MatchString(input.From)
	case ConvertNumber:
		return typ == TypeNumber && attributeFrom.MatchString(input.From)
	case ConvertStringMap, ConvertNameTagMap:
		return typ == TypeMap && input.From == "tags"
	case ConvertS3Versioning:
		return typ == TypeMap && attributeFrom.MatchString(input.From)
	case ConvertJSONList:
		return typ == TypeList && attributeFrom.MatchString(input.From)
	case ConvertALBInternal:
		return typ == TypeBool && attributeFrom.MatchString(input.From)
	case ConvertEnabled:
		return typ == TypeBool && attributeFrom.MatchString(input.From)
	case ConvertECSName:
		return typ == TypeString && input.From == "id"
	case ConvertECSCluster:
		return typ == TypeString && input.From == "attribute:cluster"
	case ConvertBindings:
		return typ == TypeMap && input.From == "attribute:load_balancer_bindings"
	case ConvertIndexMap:
		return typ == TypeMap && indexFrom.MatchString(input.From)
	case ConvertIndexList:
		return typ == TypeList && indexFrom.MatchString(input.From)
	case ConvertLinkList:
		return typ == TypeList && linkFrom.MatchString(input.From)
	case ConvertECSInsights:
		return typ == TypeList && attributeFrom.MatchString(input.From)
	case ConvertECSTaskRevision:
		return typ == TypeString && attributeFrom.MatchString(input.From)
	case ConvertECSConfig, ConvertECSStrategy:
		return typ == TypeMap && attributeFrom.MatchString(input.From)
	default:
		return false
	}
}

func validFrom(from string) bool {
	switch from {
	case "id", "arn", "region", "account", "tags":
		return true
	}
	if attributeFrom.MatchString(from) {
		return true
	}
	if indexFrom.MatchString(from) {
		return true
	}
	return linkFrom.MatchString(from)
}

func validSource(source string) bool {
	if strings.TrimSpace(source) != source {
		return false
	}
	if strings.Contains(source, "?") {
		return false
	}
	if strings.Contains(source, ".tf") {
		return false
	}
	if strings.HasPrefix(source, "file:") {
		return false
	}
	if strings.HasPrefix(source, "/") {
		return false
	}
	if strings.HasPrefix(source, ".") {
		return false
	}
	body, ok := cutSource(source)
	if !ok {
		return false
	}
	if body == "" {
		return false
	}
	if strings.HasPrefix(body, "/") {
		return false
	}
	if strings.HasPrefix(body, ".") {
		return false
	}
	return strings.Contains(body, ".git")
}

func cutSource(source string) (string, bool) {
	if body, ok := strings.CutPrefix(source, "https://"); ok {
		return body, true
	}
	if body, ok := strings.CutPrefix(source, "git::"); ok {
		return body, true
	}
	return "", false
}

func wrap(resourceType string, err error) error {
	if resourceType == "" {
		return fmt.Errorf("validate catalog: %w", err)
	}
	return fmt.Errorf("validate catalog: %s: %w", resourceType, err)
}

func clone(m Mapping) Mapping {
	out := Mapping{Name: m.Name}
	if len(m.Entries) == 0 {
		return out
	}
	out.Entries = make(map[string]Entry, len(m.Entries))
	for resourceType, entry := range m.Entries {
		out.Entries[resourceType] = cloneEntry(entry)
	}
	return out
}

func cloneEntry(entry Entry) Entry {
	entry.Inputs = slices.Clone(entry.Inputs)
	entry.Children = slices.Clone(entry.Children)
	return entry
}
