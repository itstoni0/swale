// Package projectiam gives an ID to each member of the IAM policy of a Google Cloud project.
// Discovery and the state read share this ID, so that a member in the policy matches a member in state.
package projectiam

import "strings"

// Policy is the part of an IAM policy that grants access.
type Policy struct {
	Bindings []Binding `json:"bindings"`
}

// Binding grants one role to each member.
type Binding struct {
	Role      string    `json:"role"`
	Members   []string  `json:"members"`
	Condition Condition `json:"condition"`
}

// Condition limits a binding.
// A binding without a condition has the zero Condition.
type Condition struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Expression  string `json:"expression"`
}

// MemberID returns the ID of google_project_iam_member in Terraform state.
// The form is PROJECT/ROLE/MEMBER.
// A condition adds /TITLE/DESCRIPTION/EXPRESSION.
func MemberID(project, role, member string, condition Condition) string {
	id := project + "/" + role + "/" + NormalizeMember(member)
	if condition != (Condition{}) {
		id += "/" + condition.Title + "/" + condition.Description + "/" + condition.Expression
	}
	return id
}

// NormalizeMember returns member in the form that the Terraform provider keeps in the ID.
// The API ignores the case of an email address, so the value after the type is in lower case.
// The case of a federated principal and of a special identifier has a meaning, so it stays.
func NormalizeMember(member string) string {
	prefix, rest := "", member
	if after, ok := strings.CutPrefix(member, "deleted:"); ok {
		prefix, rest = "deleted:", after
	}
	kind, value, ok := strings.Cut(rest, ":")
	switch {
	case !ok, kind == "principal", kind == "principalSet", kind == "principalHierarchy",
		strings.Contains(member, "allUsers"), strings.Contains(member, "allAuthenticatedUsers"):
		return member
	}
	return prefix + kind + ":" + strings.ToLower(value)
}
