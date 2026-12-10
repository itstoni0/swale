package inventory

import (
	"slices"
	"strings"
)

// secretWords are the name words that mark a secret-bearing field.
var secretWords = map[string]struct{}{
	"password":    {},
	"passphrase":  {},
	"secret":      {},
	"token":       {},
	"credential":  {},
	"credentials": {},
}

// normalize returns a copy of res for storage.
// The copy has no secret value.
// Empty maps and empty link lists are nil.
// Links are sorted and duplicate links are removed.
// normalize does not change res.
func normalize(res Resource) Resource {
	out := res
	out.Tags = redactMap(res.Tags)
	out.Attributes = redactMap(res.Attributes)
	out.Links = canonicalLinks(res.Links)
	return out
}

// Redact returns a copy of res with each secret value replaced by Redacted.
// Redact does not change res.
// A reader uses Redact to make sure that its output holds no secret value.
func Redact(res Resource) Resource {
	return normalize(res)
}

// redactMap returns a copy of in.
// A secret-bearing field keeps its name.
// The copy replaces a secret value with Redacted.
// An empty map returns nil.
func redactMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		if SecretName(key) && value != "" && value != Redacted {
			value = Redacted
		}
		out[key] = value
	}
	return out
}

// SecretName reports whether name is a secret-bearing field.
// The inventory store and the ledger use this one rule.
// The case of name does not matter.
// The characters _, -, ., and space split name into words.
// The word is password, passphrase, secret, token, credential, or credentials.
// The adjacent words private and key mark a field.
// The adjacent words access and key mark a field when key is the last word.
// The adjacent words access, key, and id mark a field when id is the last word.
// An access key ID is not a secret by itself, but it identifies a credential.
// A name without separators, such as AccessKeyId, matches by its suffix.
func SecretName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	parts := strings.FieldsFunc(lower, secretSep)
	for i, part := range parts {
		if _, ok := secretWords[part]; ok {
			return true
		}
		if part == "private" && i+1 < len(parts) && parts[i+1] == "key" {
			return true
		}
		if part == "access" && i+1 < len(parts) && parts[i+1] == "key" && i+2 == len(parts) {
			return true
		}
		if part == "access" && i+2 < len(parts) && parts[i+1] == "key" && parts[i+2] == "id" && i+3 == len(parts) {
			return true
		}
	}
	compact := strings.Join(parts, "")
	for _, suffix := range []string{"privatekey", "accesskey", "accesskeyid"} {
		if strings.HasSuffix(compact, suffix) {
			return true
		}
	}
	return false
}

// secretSep reports whether r splits a field name into words.
func secretSep(r rune) bool {
	switch r {
	case '_', '-', '.', ' ':
		return true
	default:
		return false
	}
}

// canonicalLinks returns a sorted copy of links with duplicates removed.
// An empty list returns nil.
func canonicalLinks(links []Link) []Link {
	if len(links) == 0 {
		return nil
	}
	ordered := append([]Link(nil), links...)
	slices.SortFunc(ordered, compareLinks)
	out := make([]Link, 0, len(ordered))
	for i, link := range ordered {
		if i > 0 && link == ordered[i-1] {
			continue
		}
		out = append(out, link)
	}
	return out
}

// compareLinks returns the order of a and b.
func compareLinks(a, b Link) int {
	if c := strings.Compare(a.Relation, b.Relation); c != 0 {
		return c
	}
	if c := strings.Compare(a.TargetType, b.TargetType); c != 0 {
		return c
	}
	return strings.Compare(a.TargetID, b.TargetID)
}

// fieldsOf returns the current fields of a normalized resource.
// Scalar fields are always present.
// Each tag, attribute, and link is its own field.
func fieldsOf(res Resource) map[string]string {
	out := map[string]string{
		"type":    res.Type,
		"id":      res.ID,
		"arn":     res.ARN,
		"account": res.Account,
		"region":  res.Region,
		"managed": string(res.Managed),
	}
	for key, value := range res.Tags {
		out["tags/"+fieldEscape(key)] = value
	}
	for key, value := range res.Attributes {
		out["attributes/"+fieldEscape(key)] = value
	}
	for _, link := range res.Links {
		name := "links/" + fieldEscape(link.Relation) + "/" + fieldEscape(link.TargetType) + "/" + fieldEscape(link.TargetID)
		out[name] = "present"
	}
	return out
}

// fieldEscape makes a field path unambiguous.
func fieldEscape(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `/`, `\/`)
	return value
}

// sameFields reports whether a and b have the same fields and values.
func sameFields(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

// blameFor returns the last change of each current field.
// The result is ordered by field name.
// A removed field is absent from the result.
func blameFor(recs []Record) []FieldBlame {
	current := map[string]FieldBlame{}
	prev := map[string]string{}
	for _, rec := range recs {
		next := fieldsOf(rec.Resource)
		// The removed field shows which version recorded the removal.
		if rec.Removed {
			next["removed"] = "true"
		}
		updated := make(map[string]FieldBlame, len(next))
		for name, value := range next {
			if old, ok := prev[name]; ok && old == value {
				updated[name] = current[name]
				continue
			}
			updated[name] = FieldBlame{
				Field:   name,
				Version: rec.Version.Number,
				Author:  rec.Version.Author,
				Reason:  rec.Version.Reason,
			}
		}
		current = updated
		prev = next
	}
	out := make([]FieldBlame, 0, len(current))
	for _, blame := range current {
		out = append(out, blame)
	}
	slices.SortFunc(out, func(a, b FieldBlame) int {
		return strings.Compare(a.Field, b.Field)
	})
	return out
}
