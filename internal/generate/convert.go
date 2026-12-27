package generate

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/inventory"
)

// secretInputs are module input names that hold a secret.
// Write uses a placeholder for each of these names.
var secretInputs = map[string]struct{}{
	"password":        {},
	"master_password": {},
	"secret":          {},
	"secret_string":   {},
	"private_key":     {},
}

var (
	secretComments = []string{
		"This input is a secret.",
		"This file uses a placeholder.",
		"Replace the placeholder before you apply this root.",
	}
	redactedComments = []string{
		"The inventory redacts this value.",
		"This file uses a placeholder.",
		"Replace the placeholder before you apply this root.",
	}
)

var numberText = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)

var numberedKey = regexp.MustCompile(`_[0-9]+(?:_|$)`)

func buildInputs(res inventory.Resource, entry catalog.Entry) ([]attrValue, map[string]struct{}, error) {
	inputs := slices.Clone(entry.Inputs)
	for _, child := range entry.Children {
		if child.Switch == "" {
			continue
		}
		inputs = append(inputs, catalog.Input{
			To:      child.Switch,
			Type:    catalog.TypeBool,
			Literal: strconv.FormatBool(childExists(res, child)),
		})
	}
	slices.SortFunc(inputs, func(a, b catalog.Input) int {
		return strings.Compare(a.To, b.To)
	})
	consumed := map[string]struct{}{}
	var attrs []attrValue
	for _, input := range inputs {
		attr, ok, keys, err := convertInput(res, input)
		if err != nil {
			return nil, nil, err
		}
		for _, key := range keys {
			consumed[key] = struct{}{}
		}
		if !ok {
			continue
		}
		attrs = append(attrs, attr)
	}
	return attrs, consumed, nil
}

func convertInput(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	if input.Literal != "" {
		return attrValue{name: input.To, value: lineValue{text: input.Literal}}, true, nil, nil
	}
	switch input.Convert {
	case catalog.ConvertBindings:
		raw := res.Attributes["load_balancer_bindings"]
		if raw == "" {
			return attrValue{}, false, nil, nil
		}
		var bindings map[string]struct {
			ARN  string `json:"target_group_arn"`
			Name string `json:"container_name"`
			Port int    `json:"container_port"`
		}
		if err := json.Unmarshal([]byte(raw), &bindings); err != nil {
			return attrValue{}, false, nil, convertErr(res, input.To, "invalid load balancer bindings")
		}
		var entries []attrValue
		for _, key := range slices.Sorted(maps.Keys(bindings)) {
			lb := bindings[key]
			if lb.ARN == "" || lb.Name == "" || lb.Port < 1 || lb.Port > 65535 {
				return attrValue{}, false, nil, convertErr(res, input.To, "invalid load balancer binding")
			}
			entries = append(entries, attrValue{name: key, value: objectValue{attrs: []attrValue{
				{name: "target_group_arn", value: lineValue{text: quoteHCL(lb.ARN)}},
				{name: "container_name", value: lineValue{text: quoteHCL(lb.Name)}},
				{name: "container_port", value: lineValue{text: strconv.Itoa(lb.Port)}},
			}}})
		}
		return attrValue{name: input.To, value: objectValue{attrs: entries}}, true, nil, nil
	case catalog.ConvertStringMap:
		return convertTags(res, input)
	case catalog.ConvertNameTagMap:
		return convertNameTags(res, input)
	case catalog.ConvertIndexList, catalog.ConvertIndexMap:
		return convertIndex(res, input)
	case catalog.ConvertLinkList:
		return convertLinkList(res, input)
	case catalog.ConvertJSONList:
		return convertJSONList(res, input)
	case catalog.ConvertS3Versioning:
		return convertVersioning(res, input)
	case catalog.ConvertECSName:
		return convertECSName(res, input)
	case catalog.ConvertECSCluster:
		return convertClusterARN(res, input)
	case catalog.ConvertECSInsights, catalog.ConvertECSConfig, catalog.ConvertECSStrategy:
		return convertECSCluster(res, input)
	case catalog.ConvertECSTaskRevision:
		return convertTaskRevision(res, input)
	default:
		return convertScalar(res, input)
	}
}

func convertTags(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	if len(res.Tags) == 0 {
		return attrValue{}, false, nil, nil
	}
	return attrValue{name: input.To, value: objectValue{attrs: tagAttrs(res, input)}}, true, nil, nil
}

// convertNameTags converts the tags like convertTags.
// When the resource has no Name tag, the map also sets Name to null.
// A module that merges { Name = var.name } into the tags then keeps the tags as they are.
func convertNameTags(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	if _, ok := res.Tags["Name"]; ok {
		return convertTags(res, input)
	}
	attrs := tagAttrs(res, input)
	at, _ := slices.BinarySearchFunc(attrs, "Name", func(a attrValue, name string) int {
		return strings.Compare(a.name, name)
	})
	attrs = slices.Insert(attrs, at, attrValue{name: "Name", value: lineValue{text: "null"}})
	return attrValue{name: input.To, value: objectValue{attrs: attrs}}, true, nil, nil
}

// tagAttrs returns one map entry for each tag, sorted by key.
func tagAttrs(res inventory.Resource, input catalog.Input) []attrValue {
	keys := slices.Sorted(maps.Keys(res.Tags))
	attrs := make([]attrValue, 0, len(keys))
	_, secret := secretInputs[input.To]
	for _, key := range keys {
		value := res.Tags[key]
		text := value
		var comments []string
		if secret || value == inventory.Redacted {
			text = placeholder
			if secret {
				comments = secretComments
			} else {
				comments = redactedComments
			}
		}
		attrs = append(attrs, attrValue{
			comments: comments,
			name:     key,
			value:    lineValue{text: quoteHCL(text)},
		})
	}
	return attrs
}

func convertIndex(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	name, suffix, hasSuffix := indexParts(input.From)
	pattern := "^" + regexp.QuoteMeta(name) + "_([0-9]+)$"
	if hasSuffix {
		pattern = "^" + regexp.QuoteMeta(name) + "_([0-9]+)_" + regexp.QuoteMeta(suffix) + "$"
	}
	re := regexp.MustCompile(pattern)
	type pair struct {
		n     int
		key   string
		value string
	}
	var pairs []pair
	for key, value := range res.Attributes {
		match := re.FindStringSubmatch(key)
		if match == nil {
			continue
		}
		n, ok := parseIndex(match[1])
		if !ok {
			continue
		}
		pairs = append(pairs, pair{n: n, key: key, value: value})
	}
	if len(pairs) == 0 {
		return attrValue{}, false, nil, nil
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		if a.n != b.n {
			return a.n - b.n
		}
		return strings.Compare(a.key, b.key)
	})
	_, secret := secretInputs[input.To]
	if secret {
		keys := make([]string, len(pairs))
		for i, pair := range pairs {
			keys[i] = pair.key
		}
		return placeholderAttr(input.To, secretComments, true), true, keys, nil
	}
	items := make([]lineValue, 0, len(pairs))
	keys := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if pair.value == inventory.Redacted {
			return attrValue{}, false, nil, convertErr(res, input.To, "the value is redacted")
		}
		keys = append(keys, pair.key)
		items = append(items, lineValue{text: quoteHCL(pair.value)})
	}
	if input.Convert == catalog.ConvertIndexMap {
		attrs := make([]attrValue, len(items))
		for i, item := range items {
			attrs[i] = attrValue{name: "policy_" + strconv.Itoa(pairs[i].n), value: item}
		}
		return attrValue{name: input.To, value: objectValue{attrs: attrs}}, true, keys, nil
	}
	return attrValue{name: input.To, value: listValue{items: items}}, true, keys, nil
}

func indexParts(from string) (string, string, bool) {
	body := strings.TrimPrefix(from, "index:")
	name, suffix, ok := strings.Cut(body, ":")
	return name, suffix, ok
}

func parseIndex(text string) (int, bool) {
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func convertLinkList(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	ids := linkIDs(res, input.From)
	if len(ids) == 0 {
		return attrValue{}, false, nil, nil
	}
	if _, secret := secretInputs[input.To]; secret {
		return placeholderAttr(input.To, secretComments, true), true, nil, nil
	}
	for _, id := range ids {
		if id == inventory.Redacted {
			return attrValue{}, false, nil, convertErr(res, input.To, "the value is redacted")
		}
	}
	items := make([]lineValue, len(ids))
	for i, id := range ids {
		items[i] = lineValue{text: quoteHCL(id)}
	}
	return attrValue{name: input.To, value: listValue{items: items}}, true, nil, nil
}

func convertJSONList(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	value, keys, ok := attributeValue(res, input.From)
	if !ok {
		return attrValue{}, false, nil, nil
	}
	_, secret := secretInputs[input.To]
	if secret || value == inventory.Redacted {
		comments := redactedComments
		if secret {
			comments = secretComments
		}
		return placeholderAttr(input.To, comments, true), true, keys, nil
	}
	if !jsonObject(value) {
		return attrValue{}, false, nil, convertErr(res, input.To, "the text is not a JSON object")
	}
	attr := attrValue{
		name:  input.To,
		value: listValue{items: []lineValue{{text: quoteHCL(value)}}},
	}
	return attr, true, keys, nil
}

func jsonObject(value string) bool {
	dec := json.NewDecoder(strings.NewReader(value))
	var probe any
	if err := dec.Decode(&probe); err != nil {
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		return false
	}
	_, ok := probe.(map[string]any)
	return ok
}

// convertVersioning builds the versioning map from the versioning status.
// The map also gets mfa_delete when discovery reads an MFA delete status.
// The provider reads mfa_delete after an import, so the discovered value plans no change.
// A change to mfa_delete needs the root user and an MFA token, so the unit never sets a value that discovery did not read.
// The map is left out when there is no versioning status.
// A map with only mfa_delete makes the module create versioning with the status Enabled.
func convertVersioning(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	value, keys, ok := attributeValue(res, input.From)
	if !ok {
		return attrValue{}, false, nil, nil
	}
	if value == inventory.Redacted {
		return attrValue{}, false, nil, convertErr(res, input.To, "the value is redacted")
	}
	if value != "Enabled" && value != "Suspended" {
		return attrValue{}, false, nil, convertErr(res, input.To, "the versioning status is not Enabled or Suspended")
	}
	var attrs []attrValue
	if mfa, mfaKeys, found := attributeValue(res, "attribute:"+mfaDeleteKey); found {
		if mfa != "Enabled" && mfa != "Disabled" {
			return attrValue{}, false, nil, convertErr(res, input.To, "the MFA delete status is not Enabled or Disabled")
		}
		attrs = append(attrs, attrValue{name: mfaDeleteKey, value: lineValue{text: quoteHCL(mfa)}})
		keys = append(keys, mfaKeys...)
	}
	attrs = append(attrs, attrValue{name: "status", value: lineValue{text: quoteHCL(value)}})
	return attrValue{name: input.To, value: objectValue{attrs: attrs}}, true, keys, nil
}

// mfaDeleteKey is the inventory attribute and the versioning map key for the MFA delete status.
const mfaDeleteKey = "mfa_delete"

// childExists reports whether the inventory resource has the child resource.
// A child with no When always exists.
func childExists(res inventory.Resource, child catalog.Child) bool {
	if child.When == "" {
		return true
	}
	_, _, ok := attributeValue(res, child.When)
	return ok
}

// childImports returns the import address of each child that exists.
// The order is the catalog order.
func childImports(res inventory.Resource, entry catalog.Entry) []string {
	var addresses []string
	for _, child := range entry.Children {
		if childExists(res, child) {
			addresses = append(addresses, child.Address)
		}
	}
	return addresses
}

func convertECSName(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	if _, secret := secretInputs[input.To]; secret || res.ID == inventory.Redacted {
		comments := redactedComments
		if _, secret := secretInputs[input.To]; secret {
			comments = secretComments
		}
		return placeholderAttr(input.To, comments, false), true, nil, nil
	}
	name, ok := serviceName(res.ID)
	if !ok {
		return attrValue{}, false, nil, convertErr(res, input.To, "the id has no name suffix")
	}
	return attrValue{name: input.To, value: lineValue{text: quoteHCL(name)}}, true, nil, nil
}

var ecsClusterARN = regexp.MustCompile(`^arn:aws:ecs:[^:/]+:[^:/]+:cluster/[^:/]+$`)

func convertClusterARN(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	attr, hasAttr := clusterAttribute(res)
	links := clusterLinkIDs(res)
	if len(links) > 1 {
		return attrValue{}, false, nil, convertErr(res, input.To, "the link has more than one target")
	}
	if !hasAttr && len(links) == 0 {
		return attrValue{}, false, nil, nil
	}
	var fromAttr string
	var fromLink string
	if hasAttr {
		built, err := formatClusterARN(res, input.To, attr)
		if err != nil {
			return attrValue{}, false, nil, err
		}
		fromAttr = built
	}
	if len(links) == 1 {
		built, err := formatClusterARN(res, input.To, links[0])
		if err != nil {
			return attrValue{}, false, nil, err
		}
		fromLink = built
	}
	if fromAttr != "" && fromLink != "" && fromAttr != fromLink {
		return attrValue{}, false, nil, convertErr(res, input.To, "the cluster link does not match the cluster attribute")
	}
	value := fromLink
	if value == "" {
		value = fromAttr
	}
	var keys []string
	if hasAttr {
		keys = []string{"cluster"}
	}
	return attrValue{name: input.To, value: lineValue{text: quoteHCL(value)}}, true, keys, nil
}

func clusterAttribute(res inventory.Resource) (string, bool) {
	value, ok := res.Attributes["cluster"]
	if !ok || value == "" {
		return "", false
	}
	return value, true
}

func clusterLinkIDs(res inventory.Resource) []string {
	seen := map[string]struct{}{}
	var ids []string
	for _, link := range res.Links {
		if link.TargetType != ecs.TypeCluster || link.TargetID == "" {
			continue
		}
		if _, ok := seen[link.TargetID]; ok {
			continue
		}
		seen[link.TargetID] = struct{}{}
		ids = append(ids, link.TargetID)
	}
	slices.Sort(ids)
	return ids
}

func formatClusterARN(res inventory.Resource, inputName, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == inventory.Redacted {
		reason := "the cluster name is empty"
		if value == inventory.Redacted {
			reason = "the value is redacted"
		}
		return "", convertErr(res, inputName, reason)
	}
	if strings.HasPrefix(value, "arn:") {
		if !ecsClusterARN.MatchString(value) {
			return "", convertErr(res, inputName, "the cluster ARN is not valid")
		}
		return value, nil
	}
	if strings.ContainsAny(value, ":/") {
		return "", convertErr(res, inputName, "the cluster name is not valid")
	}
	region := strings.TrimSpace(res.Region)
	account := strings.TrimSpace(res.Account)
	if region == "" || account == "" || strings.ContainsAny(region, ":/") || strings.ContainsAny(account, ":/") {
		return "", convertErr(res, inputName, "the cluster ARN needs a region and an account")
	}
	return "arn:aws:ecs:" + region + ":" + account + ":cluster/" + value, nil
}

func serviceName(id string) (string, bool) {
	index := strings.LastIndex(id, "/")
	if index <= 0 || index == len(id)-1 {
		return "", false
	}
	return id[index+1:], true
}

func convertScalar(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	if strings.HasPrefix(input.From, "link:") {
		ids := linkIDs(res, input.From)
		if len(ids) == 0 {
			return attrValue{}, false, nil, nil
		}
		if len(ids) > 1 {
			return attrValue{}, false, nil, convertErr(res, input.To, "the link has more than one target")
		}
		text, comments, err := scalarText(res, input, ids[0])
		if err != nil {
			return attrValue{}, false, nil, err
		}
		return attrValue{name: input.To, comments: comments, value: lineValue{text: text}}, true, nil, nil
	}
	value, keys, ok := scalarSource(res, input.From)
	if !ok {
		return attrValue{}, false, nil, nil
	}
	text, comments, err := scalarText(res, input, value)
	if err != nil {
		return attrValue{}, false, nil, err
	}
	return attrValue{name: input.To, comments: comments, value: lineValue{text: text}}, true, keys, nil
}

func scalarSource(res inventory.Resource, from string) (string, []string, bool) {
	switch from {
	case "id":
		return res.ID, nil, res.ID != ""
	case "arn":
		return res.ARN, nil, res.ARN != ""
	case "region":
		return res.Region, nil, res.Region != ""
	case "account":
		return res.Account, nil, res.Account != ""
	}
	return attributeValue(res, from)
}

func attributeValue(res inventory.Resource, from string) (string, []string, bool) {
	name := strings.TrimPrefix(from, "attribute:")
	value, found := res.Attributes[name]
	if !found || value == "" {
		return "", nil, false
	}
	return value, []string{name}, true
}

func scalarText(res inventory.Resource, input catalog.Input, value string) (string, []string, error) {
	_, secret := secretInputs[input.To]
	redacted := value == inventory.Redacted
	if secret || redacted {
		if input.Type != "" && input.Type != catalog.TypeString {
			reason := "the value is redacted"
			if secret && !redacted {
				reason = "a secret input must be a string"
			}
			return "", nil, convertErr(res, input.To, reason)
		}
		comments := redactedComments
		if secret {
			comments = secretComments
		}
		return quoteHCL(placeholder), comments, nil
	}
	switch input.Convert {
	case "", catalog.ConvertECSName:
		return quoteHCL(value), nil, nil
	case catalog.ConvertBool:
		if value != "true" && value != "false" {
			return "", nil, convertErr(res, input.To, "the text is not true or false")
		}
		return value, nil, nil
	case catalog.ConvertNumber:
		if !numberText.MatchString(value) {
			return "", nil, convertErr(res, input.To, "the text is not a whole number")
		}
		return value, nil, nil
	case catalog.ConvertALBInternal:
		switch value {
		case "internal":
			return "true", nil, nil
		case "internet-facing":
			return "false", nil, nil
		default:
			return "", nil, convertErr(res, input.To, "the scheme is not internal or internet-facing")
		}
	case catalog.ConvertEnabled:
		switch value {
		case "ENABLED":
			return "true", nil, nil
		case "DISABLED":
			return "false", nil, nil
		default:
			return "", nil, convertErr(res, input.To, "the text is not ENABLED or DISABLED")
		}
	default:
		return "", nil, convertErr(res, input.To, "the conversion is not supported")
	}
}

func linkIDs(res inventory.Resource, from string) []string {
	body := strings.TrimPrefix(from, "link:")
	relation, targetType, _ := strings.Cut(body, ":")
	seen := map[string]struct{}{}
	var ids []string
	for _, link := range res.Links {
		if link.Relation != relation || link.TargetType != targetType {
			continue
		}
		if link.TargetID == "" {
			continue
		}
		if _, ok := seen[link.TargetID]; ok {
			continue
		}
		seen[link.TargetID] = struct{}{}
		ids = append(ids, link.TargetID)
	}
	slices.Sort(ids)
	return ids
}

func numberedItems(res inventory.Resource, consumed map[string]struct{}) []Item {
	var names []string
	for key := range res.Attributes {
		if _, ok := consumed[key]; ok {
			continue
		}
		if !numberedKey.MatchString(key) {
			continue
		}
		names = append(names, key)
	}
	slices.Sort(names)
	items := make([]Item, len(names))
	for i, name := range names {
		items[i] = Item{
			Type:   res.Type,
			ID:     res.ID,
			Name:   name,
			Reason: "numbered attribute",
		}
	}
	return items
}

const placeholder = "replace-me"

func placeholderAttr(name string, comments []string, list bool) attrValue {
	item := lineValue{text: quoteHCL(placeholder)}
	attr := attrValue{name: name, comments: comments}
	if list {
		attr.value = listValue{items: []lineValue{item}}
		return attr
	}
	attr.value = item
	return attr
}

func convertErr(res inventory.Resource, inputName, reason string) error {
	return fmt.Errorf("generate roots: %s %s: input %s: %w: %s", res.Type, res.ID, inputName, ErrConvert, reason)
}
