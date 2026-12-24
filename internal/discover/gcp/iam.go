package gcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/itstoni0/swale/internal/gcpread"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/projectiam"
)

// These resource types match the Terraform resource types.
const (
	TypeServiceAccount    = "google_service_account"
	TypeServiceAccountKey = "google_service_account_key"
	TypeCustomRole        = "google_project_iam_custom_role"
	TypeIAMMember         = "google_project_iam_member"
)

// These errors tell why an IAM answer is not valid.
var (
	ErrServiceAccount = errors.New("the answer holds a service account or a key that is not valid")
	ErrRole           = errors.New("the answer holds a role that is not valid")
	ErrPolicy         = errors.New("the answer is not a valid IAM policy")
)

// serviceAccount is the part of an IAM item that DiscoverServiceAccounts uses.
type serviceAccount struct {
	Email       string `json:"email"`
	ProjectID   string `json:"projectId"`
	UniqueID    string `json:"uniqueId"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Disabled    bool   `json:"disabled"`
}

// serviceAccountKey is the part of a key that DiscoverServiceAccounts uses.
// serviceAccountKey has no field for key data, so that key data in an answer is never decoded.
type serviceAccountKey struct {
	Name          string `json:"name"`
	KeyType       string `json:"keyType"`
	KeyOrigin     string `json:"keyOrigin"`
	KeyAlgorithm  string `json:"keyAlgorithm"`
	ValidAfter    string `json:"validAfterTime"`
	ValidBefore   string `json:"validBeforeTime"`
	Disabled      bool   `json:"disabled"`
	DisableReason string `json:"disableReason"`
}

// role is the part of an IAM role that DiscoverRoles uses.
type role struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Stage       string   `json:"stage"`
	Deleted     bool     `json:"deleted"`
	Permissions []string `json:"includedPermissions"`
}

// serviceAccountID returns the inventory ID of a service account.
func serviceAccountID(project, email string) string {
	return ProjectID(project) + "/serviceAccounts/" + email
}

// serviceAccountLink returns the link from a key to its service account.
func serviceAccountLink(project, email string) inventory.Link {
	return inventory.Link{Relation: RelationUses, TargetType: TypeServiceAccount, TargetID: serviceAccountID(project, email)}
}

// DiscoverServiceAccounts reads the service accounts of the project and their user-managed keys.
// Google rotates each system-managed key, so DiscoverServiceAccounts ignores those keys.
// DiscoverServiceAccounts returns no resource when a call fails.
func DiscoverServiceAccounts(ctx context.Context, session *gcpread.Session) ([]inventory.Resource, error) {
	if session == nil {
		return nil, fmt.Errorf("discover service accounts: %w", ErrNilSession)
	}
	project := session.Project()
	path := "/v1/" + ProjectID(project) + "/serviceAccounts"
	accounts, err := gcpread.List[serviceAccount](ctx, session, gcpread.Call{
		Method: http.MethodGet, Host: gcpread.HostIAM, Path: path, Query: url.Values{"pageSize": {"100"}},
	}, "accounts")
	if err != nil {
		return nil, fmt.Errorf("discover service accounts: %w", err)
	}
	var out []inventory.Resource
	for _, account := range accounts {
		if account.Email == "" || account.ProjectID != project {
			return nil, fmt.Errorf("discover service accounts: %w: %q", ErrServiceAccount, account.Email)
		}
		out = append(out, inventory.Resource{
			Type:    TypeServiceAccount,
			ID:      serviceAccountID(project, account.Email),
			Account: project,
			Managed: inventory.StatusUnknown,
			Attributes: map[string]string{
				"email":        account.Email,
				"unique_id":    account.UniqueID,
				"display_name": account.DisplayName,
				"description":  account.Description,
				"disabled":     strconv.FormatBool(account.Disabled),
			},
			Links: []inventory.Link{ProjectLink(project)},
		})
		keys, err := gcpread.List[serviceAccountKey](ctx, session, gcpread.Call{
			Method: http.MethodGet, Host: gcpread.HostIAM, Path: path + "/" + account.Email + "/keys", Query: url.Values{"keyTypes": {"USER_MANAGED"}},
		}, "keys")
		if err != nil {
			return nil, fmt.Errorf("discover service account keys: %w", err)
		}
		for _, key := range keys {
			if key.KeyType == "SYSTEM_MANAGED" {
				continue
			}
			parts := strings.Split(key.Name, "/")
			if len(parts) != 6 || parts[3] != account.Email || parts[4] != "keys" || parts[5] == "" {
				return nil, fmt.Errorf("discover service account keys: %w: %q", ErrServiceAccount, key.Name)
			}
			out = append(out, inventory.Resource{
				Type:    TypeServiceAccountKey,
				ID:      serviceAccountID(project, account.Email) + "/keys/" + parts[5],
				Account: project,
				Managed: inventory.StatusUnknown,
				Attributes: map[string]string{
					"key_id":                parts[5],
					"service_account_email": account.Email,
					"key_type":              key.KeyType,
					"key_origin":            key.KeyOrigin,
					"key_algorithm":         key.KeyAlgorithm,
					"valid_after":           key.ValidAfter,
					"valid_before":          key.ValidBefore,
					"disabled":              strconv.FormatBool(key.Disabled),
					"disable_reason":        key.DisableReason,
				},
				Links: []inventory.Link{ProjectLink(project), serviceAccountLink(project, account.Email)},
			})
		}
	}
	return out, nil
}

// DiscoverRoles reads the custom roles of the project.
// DiscoverRoles returns no resource when a call fails.
func DiscoverRoles(ctx context.Context, session *gcpread.Session) ([]inventory.Resource, error) {
	if session == nil {
		return nil, fmt.Errorf("discover custom roles: %w", ErrNilSession)
	}
	project := session.Project()
	prefix := ProjectID(project) + "/roles"
	roles, err := gcpread.List[role](ctx, session, gcpread.Call{
		Method: http.MethodGet, Host: gcpread.HostIAM, Path: "/v1/" + prefix, Query: url.Values{"view": {"FULL"}},
	}, "roles")
	if err != nil {
		return nil, fmt.Errorf("discover custom roles: %w", err)
	}
	var out []inventory.Resource
	for _, r := range roles {
		if r.Deleted {
			continue
		}
		id, ok := strings.CutPrefix(r.Name, prefix+"/")
		if !ok || id == "" {
			return nil, fmt.Errorf("discover custom roles: %w: %q", ErrRole, r.Name)
		}
		out = append(out, inventory.Resource{
			Type:    TypeCustomRole,
			ID:      r.Name,
			Account: project,
			Managed: inventory.StatusUnknown,
			Attributes: map[string]string{
				"role_id":     id,
				"title":       r.Title,
				"description": r.Description,
				"stage":       r.Stage,
				"permissions": sortedJSON(r.Permissions, strings.Compare),
			},
			Links: []inventory.Link{ProjectLink(project)},
		})
	}
	return out, nil
}

// DiscoverMembers reads each member of the IAM policy of the project.
// A member can be the email address of a person.
// DiscoverMembers does not read the policy of the folder or of the organization.
// DiscoverMembers returns no resource when the call fails.
func DiscoverMembers(ctx context.Context, session *gcpread.Session) ([]inventory.Resource, error) {
	if session == nil {
		return nil, fmt.Errorf("discover IAM members: %w", ErrNilSession)
	}
	project := session.Project()
	var policy struct {
		projectiam.Policy
		Etag string `json:"etag"`
	}
	// Without version 3, the answer hides the conditions.
	err := session.Read(ctx, gcpread.Call{
		Method: http.MethodPost, Host: gcpread.HostResourceManager, Path: "/v3/" + ProjectID(project) + ":getIamPolicy",
		Body: `{"options":{"requestedPolicyVersion":3}}`,
	}, &policy)
	if err != nil {
		return nil, fmt.Errorf("discover IAM members: %w", err)
	}
	// Each policy has an etag. An answer without an etag must not remove each member.
	if policy.Etag == "" {
		return nil, fmt.Errorf("discover IAM members: %w", ErrPolicy)
	}
	var out []inventory.Resource
	for _, binding := range policy.Bindings {
		for _, member := range binding.Members {
			if binding.Role == "" || member == "" {
				return nil, fmt.Errorf("discover IAM members: %w", ErrPolicy)
			}
			res := inventory.Resource{
				Type:       TypeIAMMember,
				ID:         projectiam.MemberID(project, binding.Role, member, binding.Condition),
				Account:    project,
				Managed:    inventory.StatusUnknown,
				Attributes: map[string]string{"project": project, "role": binding.Role, "member": projectiam.NormalizeMember(member)},
				Links:      []inventory.Link{ProjectLink(project)},
			}
			if binding.Condition != (projectiam.Condition{}) {
				res.Attributes["condition_title"] = binding.Condition.Title
				res.Attributes["condition_description"] = binding.Condition.Description
				res.Attributes["condition_expression"] = binding.Condition.Expression
			}
			out = append(out, res)
		}
	}
	return out, nil
}
