package managed

import (
	"encoding/json"

	"github.com/itstoni0/swale/internal/projectiam"
)

// These Google Cloud types need a rule of their own.
const (
	typeAccountKey = "google_service_account_key"
	typeIAMMember  = "google_project_iam_member"
	typeIAMBinding = "google_project_iam_binding"
	typeIAMPolicy  = "google_project_iam_policy"
)

// addMembers adds each project IAM member that a binding or a policy in state manages.
// Discovery gives each member of a project as google_project_iam_member.
// Terraform can manage the same member with google_project_iam_binding or with google_project_iam_policy.
// addMembers ignores a value that does not have the form of the provider.
func addMembers(ids map[string]struct{}, typ string, values map[string]any) {
	var bindings []projectiam.Binding
	switch typ {
	case typeIAMBinding:
		// In state, condition is a list with at most one item.
		var binding struct {
			Role      string                 `json:"role"`
			Members   []string               `json:"members"`
			Condition []projectiam.Condition `json:"condition"`
		}
		// The values come from JSON, so Marshal cannot fail.
		data, _ := json.Marshal(values)
		if json.Unmarshal(data, &binding) != nil {
			return
		}
		one := projectiam.Binding{Role: binding.Role, Members: binding.Members}
		if len(binding.Condition) != 0 {
			one.Condition = binding.Condition[0]
		}
		bindings = append(bindings, one)
	case typeIAMPolicy:
		text, _ := values["policy_data"].(string)
		var policy projectiam.Policy
		if json.Unmarshal([]byte(text), &policy) != nil {
			return
		}
		bindings = policy.Bindings
	}
	project, _ := values["project"].(string)
	for _, binding := range bindings {
		for _, member := range binding.Members {
			addIdentity(ids, typeIAMMember, projectiam.MemberID(project, binding.Role, member, binding.Condition))
		}
	}
}
