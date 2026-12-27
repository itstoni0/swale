package generate

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/inventory"
)

// listenerBlocks returns one default_action block for each default action of the listener.
func listenerBlocks(res inventory.Resource) ([]block, error) {
	raw := res.Attributes["default_actions"]
	if raw == "" {
		return nil, nil
	}
	var actions []alb.ListenerAction
	if err := json.Unmarshal([]byte(raw), &actions); err != nil {
		return nil, convertErr(res, "default_action", "invalid listener action data")
	}
	var blocks []block
	for _, a := range actions {
		action := block{kind: "default_action", attrs: []attrValue{{name: "type", value: lineValue{text: quoteHCL(a.Type)}}}}
		if a.Order != nil {
			action.attrs = append(action.attrs, attrValue{name: "order", value: lineValue{text: fmt.Sprint(*a.Order)}})
		}
		switch a.Type {
		case "forward":
			if a.Target != "" {
				action.attrs = append(action.attrs, attrValue{name: "target_group_arn", value: lineValue{text: quoteHCL(a.Target)}})
				break
			}
			forward := block{kind: "forward"}
			for _, group := range a.Groups {
				target := block{kind: "target_group", attrs: []attrValue{{name: "arn", value: lineValue{text: quoteHCL(group.ARN)}}}}
				if group.Weight != nil {
					target.attrs = append(target.attrs, attrValue{name: "weight", value: lineValue{text: fmt.Sprint(*group.Weight)}})
				}
				forward.blocks = append(forward.blocks, target)
			}
			action.blocks = []block{forward}
		case "redirect", "fixed-response":
			nested, attrs := block{kind: "redirect"}, a.Redirect
			if a.Type == "fixed-response" {
				nested, attrs = block{kind: "fixed_response"}, a.Fixed
			}
			for _, k := range slices.Sorted(maps.Keys(attrs)) {
				if !hclIdent.MatchString(k) {
					return nil, convertErr(res, "default_action", "invalid attribute name")
				}
				nested.attrs = append(nested.attrs, attrValue{name: k, value: lineValue{text: quoteHCL(attrs[k])}})
			}
			action.blocks = []block{nested}
		default:
			return nil, convertErr(res, "default_action", "unsupported listener action type")
		}
		blocks = append(blocks, action)
	}
	return blocks, nil
}
