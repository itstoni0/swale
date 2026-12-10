package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/itstoni0/swale/internal/inventory"
)

// redactPlan returns plan JSON with each secret value removed.
// An empty plan becomes null.
// Terraform marks a secret with sensitive_values, after_sensitive, or before_sensitive.
// A secret field name also marks a field.
// inventory.SecretName is the name rule, so the ledger and the inventory store use one rule.
func redactPlan(raw []byte) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage("null"), nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadPlan, err)
	}
	_, err := dec.Token()
	if err == nil {
		return nil, fmt.Errorf("%w: extra data after the JSON value", ErrBadPlan)
	}
	if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %v", ErrBadPlan, err)
	}
	buf, err := encodeValue(redactNode(value))
	if err != nil {
		return nil, err
	}
	return buf, nil
}

func redactNode(value any) any {
	switch node := value.(type) {
	case map[string]any:
		return redactObject(node)
	case []any:
		out := make([]any, len(node))
		for i, item := range node {
			out[i] = redactNode(item)
		}
		return out
	default:
		return value
	}
}

func redactObject(obj map[string]any) map[string]any {
	out := make(map[string]any, len(obj))
	masked := map[string]struct{}{}
	pairs := []struct {
		data string
		mask string
	}{
		{data: "values", mask: "sensitive_values"},
		{data: "after", mask: "after_sensitive"},
		{data: "before", mask: "before_sensitive"},
	}
	for _, pair := range pairs {
		mask, hasMask := obj[pair.mask]
		_, hasData := obj[pair.data]
		if hasMask && hasData {
			out[pair.data] = applyMask(obj[pair.data], mask)
			masked[pair.data] = struct{}{}
		}
	}
	if sens, ok := obj["sensitive"].(bool); ok && sens {
		if _, ok := obj["value"]; ok {
			out["value"] = Redacted
			masked["value"] = struct{}{}
		}
	}
	for key, value := range obj {
		if _, done := masked[key]; done {
			continue
		}
		if inventory.SecretName(key) {
			out[key] = redactSecretValue(value)
			continue
		}
		out[key] = redactNode(value)
	}
	return out
}

func applyMask(value, mask any) any {
	switch typed := mask.(type) {
	case bool:
		if typed {
			return Redacted
		}
		return redactNode(value)
	case map[string]any:
		obj, ok := value.(map[string]any)
		if !ok {
			return mismatch(value, typed)
		}
		out := make(map[string]any, len(obj))
		for key, item := range obj {
			if inventory.SecretName(key) {
				out[key] = redactSecretValue(item)
				continue
			}
			if itemMask, ok := typed[key]; ok {
				out[key] = applyMask(item, itemMask)
				continue
			}
			out[key] = redactNode(item)
		}
		return out
	case []any:
		items, ok := value.([]any)
		if !ok {
			return mismatch(value, typed)
		}
		out := make([]any, len(items))
		for i, item := range items {
			if i < len(typed) {
				out[i] = applyMask(item, typed[i])
				continue
			}
			out[i] = redactNode(item)
		}
		return out
	default:
		return redactNode(value)
	}
}

func mismatch(value, mask any) any {
	if maskMarksSensitive(mask) {
		return Redacted
	}
	return redactNode(value)
}

func maskMarksSensitive(mask any) bool {
	switch typed := mask.(type) {
	case bool:
		return typed
	case map[string]any:
		for _, item := range typed {
			if maskMarksSensitive(item) {
				return true
			}
		}
	case []any:
		for _, item := range typed {
			if maskMarksSensitive(item) {
				return true
			}
		}
	}
	return false
}

func redactSecretValue(value any) any {
	switch text := value.(type) {
	case string:
		if text == "" || text == Redacted {
			return text
		}
		return Redacted
	case bool:
		// A sensitivity mask stores true or false under the field name.
		return value
	default:
		return Redacted
	}
}
