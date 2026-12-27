package generate_test

import (
	"strings"
	"testing"
)

// TestSecurityGroupUnitKeepsExistingRules checks a security group with discovered rules.
// The security-group module v6.0.0 removes each rule that the unit does not give when enable_exclusive_rules is true.
// The unit must turn off exclusive rules and must not give the module a rule.
// A rule from the module is a new resource, so the plan is then not only the import.
func TestSecurityGroupUnitKeepsExistingRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules map[string]string
	}{
		{name: "rules", rules: map[string]string{
			"ingress_rule_count":   "2",
			"ingress_1_protocol":   "tcp",
			"ingress_1_from_port":  "443",
			"ingress_1_to_port":    "443",
			"ingress_1_source":     "10.20.0.0/16",
			"ingress_2_protocol":   "tcp",
			"ingress_2_from_port":  "5432",
			"ingress_2_to_port":    "5432",
			"ingress_2_source":     "sg-0peer",
			"egress_rule_count":    "1",
			"egress_1_protocol":    "-1",
			"egress_1_from_port":   "",
			"egress_1_to_port":     "",
			"egress_1_destination": "0.0.0.0/0",
		}},
		{name: "no rules", rules: map[string]string{"ingress_rule_count": "0", "egress_rule_count": "0"}},
		{name: "rules not read", rules: map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := securityGroupWithLinks("sg-1", "vpc-1")
			for key, value := range tc.rules {
				res.Attributes[key] = value
			}
			text := writeOne(t, res)
			if !hasAssign(text, "enable_exclusive_rules", "false") {
				t.Fatalf("unit does not turn off exclusive rules\n%s", text)
			}
			for _, absent := range []string{"ingress", "egress", "10.20.0.0/16", "sg-0peer", "0.0.0.0/0", "aws_vpc_security_group"} {
				if strings.Contains(text, absent) {
					t.Fatalf("unit contains %q\n%s", absent, text)
				}
			}
			if strings.Count(text, "import {") != 1 || !strings.Contains(text, "to = module.security_group-sg-1.aws_security_group.this[0]") {
				t.Fatalf("unit must import only the security group\n%s", text)
			}
		})
	}
}
