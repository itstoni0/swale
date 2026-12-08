package generate

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/inventory"
)

func listenerBlocks(res inventory.Resource) ([]string, error) {
	raw := res.Attributes["default_actions"]
	if raw == "" {
		return nil, nil
	}
	var actions []alb.ListenerAction
	if err := json.Unmarshal([]byte(raw), &actions); err != nil {
		return nil, convertErr(res, "default_action", "invalid listener action data")
	}
	var blocks []string
	for _, a := range actions {
		var body strings.Builder
		fmt.Fprintf(&body, "  default_action {\n    type = %s\n", quoteHCL(a.Type))
		if a.Order != nil {
			fmt.Fprintf(&body, "    order = %d\n", *a.Order)
		}
		switch a.Type {
		case "forward":
			if a.Target != "" {
				fmt.Fprintf(&body, "    target_group_arn = %s\n", quoteHCL(a.Target))
			} else {
				body.WriteString("    forward {\n")
				for _, group := range a.Groups {
					fmt.Fprintf(&body, "      target_group {\n        arn = %s\n", quoteHCL(group.ARN))
					if group.Weight != nil {
						fmt.Fprintf(&body, "        weight = %d\n", *group.Weight)
					}
					body.WriteString("      }\n")
				}
				body.WriteString("    }\n")
			}
		case "redirect", "fixed-response":
			name, attrs := "redirect", a.Redirect
			if a.Type == "fixed-response" {
				name, attrs = "fixed_response", a.Fixed
			}
			fmt.Fprintf(&body, "    %s {\n", name)
			for _, k := range slices.Sorted(maps.Keys(attrs)) {
				if !hclIdent.MatchString(k) {
					return nil, convertErr(res, "default_action", "invalid attribute name")
				}
				fmt.Fprintf(&body, "      %s = %s\n", k, quoteHCL(attrs[k]))
			}
			body.WriteString("    }\n")
		default:
			return nil, convertErr(res, "default_action", "unsupported listener action type")
		}
		body.WriteString("  }\n")
		blocks = append(blocks, body.String())
	}
	return blocks, nil
}
