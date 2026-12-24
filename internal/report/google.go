package report

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/standards"
)

// resultNotRead is the Result of a finding that tells that a rule could not read its data.
const resultNotRead = "not-read"

// maxKeyAge is the maximum age of a service account key.
const maxKeyAge = 90 * 24 * time.Hour

// googleRule grades one resource type of a Google Cloud project.
// fails tells if the resource breaks the rule.
// fails also names the value that the inventory does not hold, and the rule then has no result.
type googleRule struct {
	id    string
	typ   string
	fails func(r inventory.Resource, projectNumber string, now time.Time) (failed bool, missing string)
}

// googleRules holds each rule of the gcp area.
// The rules do not use each other.
var googleRules = []googleRule{
	{"SWL-GCP-001", "google_apikeys_key", apiKeyOpen},
	{"SWL-GCP-002", "google_service_account_key", keyTooOld},
	{"SWL-GCP-003", "google_project_iam_member", accountHasBasicRole},
	{"SWL-GCP-004", "google_project_iam_member", defaultAccountIsEditor},
}

// gradeGoogle grades each Google Cloud project that inv or read holds.
// read holds the resource types that the last scan of each project read.
// When that scan did not read the type of a rule, gradeGoogle adds one not-read finding for the project.
// It then also grades the resources of an earlier scan.
func gradeGoogle(inv inventory.Inventory, read map[string][]string, now time.Time) []Finding {
	projects := map[string]bool{}
	for project := range read {
		projects[project] = true
	}
	numbers := map[string]string{}
	for _, r := range inv.Resources {
		if !strings.HasPrefix(r.Type, "google_") {
			continue
		}
		projects[r.Account] = true
		if r.Type == "google_project" {
			numbers[r.Account] = r.Attributes["number"]
		}
	}
	var out []Finding
	for _, rule := range googleRules {
		listed, _ := standards.Lookup(rule.id)
		notRead := func(resource, text string) {
			out = append(out, Finding{Rule: rule.id, Severity: listed.Severity, Resource: resource, Reason: "Not read: " + text, Result: resultNotRead})
		}
		for project := range projects {
			if !slices.Contains(read[project], rule.typ) {
				notRead("google_project/projects/"+project, fmt.Sprintf("The last scan of the project did not read the type %s. This rule has no result for the current resources.", rule.typ))
			}
		}
		for _, r := range inv.Resources {
			if r.Type != rule.typ {
				continue
			}
			resource := r.Type + "/" + r.ID
			failed, missing := rule.fails(r, numbers[r.Account], now)
			if missing != "" {
				notRead(resource, fmt.Sprintf("The inventory does not hold %s. This rule has no result for this resource.", missing))
			} else if failed {
				out = append(out, Finding{Rule: rule.id, Severity: listed.Severity, Resource: resource, Reason: reasons[rule.id]})
			}
		}
	}
	return out
}

// apiKeyOpen reports whether an API key has no API restriction.
func apiKeyOpen(r inventory.Resource, _ string, _ time.Time) (bool, string) {
	var targets []json.RawMessage
	if json.Unmarshal([]byte(r.Attributes["api_targets"]), &targets) != nil || targets == nil {
		return false, "a valid list in api_targets"
	}
	return len(targets) == 0, ""
}

// keyTooOld reports whether a service account key is older than maxKeyAge.
// A person can upload a key with a date in the future, and that date does not tell the age.
func keyTooOld(r inventory.Resource, _ string, now time.Time) (bool, string) {
	created, err := time.Parse(time.RFC3339, r.Attributes["valid_after"])
	if err != nil || created.After(now) {
		return false, "a usable date in valid_after"
	}
	return now.Sub(created) > maxKeyAge, ""
}

// basicRoles holds the basic roles and the legacy basic roles.
var basicRoles = []string{"roles/admin", "roles/writer", "roles/reader", "roles/owner", "roles/editor", "roles/viewer"}

// googleAPIsAgent matches the Google APIs Service Agent of one project.
var googleAPIsAgent = regexp.MustCompile(`^serviceAccount:([0-9]+)@cloudservices\.gserviceaccount\.com$`)

// accountHasBasicRole reports whether a member is a service account with a basic role.
// Google gives the editor role to the Google APIs Service Agent of a project, so that one grant does not fail.
func accountHasBasicRole(r inventory.Resource, projectNumber string, _ time.Time) (bool, string) {
	role, member := r.Attributes["role"], r.Attributes["member"]
	if role == "" || member == "" {
		return false, "the role and the member"
	}
	if !strings.HasPrefix(member, "serviceAccount:") || !slices.Contains(basicRoles, role) {
		return false, ""
	}
	if agent := googleAPIsAgent.FindStringSubmatch(member); agent != nil && role == "roles/editor" {
		if projectNumber == "" {
			return false, "the project number that identifies the Google APIs Service Agent"
		}
		return agent[1] != projectNumber, ""
	}
	return true, ""
}

// defaultAccount matches the default service account of Compute Engine and of App Engine.
var defaultAccount = regexp.MustCompile(`^serviceAccount:([0-9]+-compute@developer|[^@]+@appspot)\.gserviceaccount\.com$`)

// defaultAccountIsEditor reports whether a member is a default service account with the editor role.
func defaultAccountIsEditor(r inventory.Resource, _ string, _ time.Time) (bool, string) {
	role, member := r.Attributes["role"], r.Attributes["member"]
	if role == "" || member == "" {
		return false, "the role and the member"
	}
	return role == "roles/editor" && defaultAccount.MatchString(member), ""
}
