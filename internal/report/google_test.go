package report

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/standards"
)

var googleNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// allRead tells that the last scan of sample-project read the type of each rule.
var allRead = map[string][]string{"sample-project": {"google_apikeys_key", "google_project", "google_project_iam_member", "google_service_account_key"}}

func google(typ, id string, attrs map[string]string) inventory.Resource {
	return inventory.Resource{Type: typ, ID: id, Account: "sample-project", Attributes: attrs}
}

// results returns the result of rule for each finding: fail or not-read.
func results(rule string, findings []Finding) []string {
	var out []string
	for _, f := range findings {
		if f.Rule != rule {
			continue
		}
		if f.Result == "" {
			out = append(out, "fail")
		} else {
			out = append(out, f.Result)
		}
	}
	return out
}

func TestGoogleRules(t *testing.T) {
	const (
		pass    = ""
		fail    = "fail"
		notRead = "not-read"

		app        = "serviceAccount:app@sample-project.iam.gserviceaccount.com"
		compute    = "serviceAccount:123456789012-compute@developer.gserviceaccount.com"
		appEngine  = "serviceAccount:sample-project@appspot.gserviceaccount.com"
		agent      = "serviceAccount:123456789012@cloudservices.gserviceaccount.com"
		otherAgent = "serviceAccount:210987654321@cloudservices.gserviceaccount.com"
	)
	targets := func(v string) map[string]string { return map[string]string{"api_targets": v} }
	created := func(age time.Duration) map[string]string {
		return map[string]string{"valid_after": googleNow.Add(-age).Format(time.RFC3339Nano)}
	}
	grant := func(role, member string) map[string]string { return map[string]string{"role": role, "member": member} }
	day := 24 * time.Hour
	tests := []struct {
		name, rule string
		attrs      map[string]string
		want       string
	}{
		{"one API", "SWL-GCP-001", targets(`[{"service":"fcm.googleapis.com"}]`), pass},
		{"no API", "SWL-GCP-001", targets(`[]`), fail},
		{"an Android restriction does not replace it", "SWL-GCP-001", map[string]string{"api_targets": "[]", "application_restriction": "android"}, fail},
		{"the key of Firebase without a restriction", "SWL-GCP-001", map[string]string{"api_targets": "[]", "display_name": "Android key (auto created by Firebase)"}, fail},
		{"no value", "SWL-GCP-001", nil, notRead},
		{"null", "SWL-GCP-001", targets(`null`), notRead},
		{"not a list", "SWL-GCP-001", targets(`{}`), notRead},

		{"new key", "SWL-GCP-002", created(day), pass},
		{"created now", "SWL-GCP-002", created(0), pass},
		{"exactly 90 days", "SWL-GCP-002", created(90 * day), pass},
		{"more than 90 days", "SWL-GCP-002", created(90*day + time.Nanosecond), fail},
		{"a time zone", "SWL-GCP-002", map[string]string{"valid_after": "2026-09-02T14:00:01+04:00"}, pass},
		{"old disabled key", "SWL-GCP-002", map[string]string{"valid_after": "2025-01-01T00:00:00Z", "disabled": "true"}, fail},
		{"no date", "SWL-GCP-002", map[string]string{"valid_after": ""}, notRead},
		{"not a date", "SWL-GCP-002", map[string]string{"valid_after": "yesterday"}, notRead},
		{"date in the future", "SWL-GCP-002", created(-time.Second), notRead},

		{"predefined role", "SWL-GCP-003", grant("roles/firebase.sdkAdminServiceAgent", app), pass},
		{"owner", "SWL-GCP-003", grant("roles/owner", app), fail},
		{"editor", "SWL-GCP-003", grant("roles/editor", app), fail},
		{"viewer", "SWL-GCP-003", grant("roles/viewer", app), fail},
		{"admin", "SWL-GCP-003", grant("roles/admin", app), fail},
		{"writer", "SWL-GCP-003", grant("roles/writer", app), fail},
		{"reader", "SWL-GCP-003", grant("roles/reader", app), fail},
		{"account of a different project", "SWL-GCP-003", grant("roles/editor", "serviceAccount:ci@other-project.iam.gserviceaccount.com"), fail},
		{"person who owns the project", "SWL-GCP-003", grant("roles/owner", "user:ada@example.com"), pass},
		{"deleted account", "SWL-GCP-003", grant("roles/owner", "deleted:serviceAccount:app@sample-project.iam.gserviceaccount.com?uid=1"), pass},
		{"Google APIs Service Agent", "SWL-GCP-003", grant("roles/editor", agent), pass},
		{"Google APIs Service Agent as owner", "SWL-GCP-003", grant("roles/owner", agent), fail},
		{"Google APIs Service Agent of a different project", "SWL-GCP-003", grant("roles/editor", otherAgent), fail},
		{"other service agent", "SWL-GCP-003", grant("roles/editor", "serviceAccount:service-123456789012@containerregistry.iam.gserviceaccount.com"), fail},
		{"an account that looks like the agent", "SWL-GCP-003", grant("roles/editor", "serviceAccount:x123456789012@cloudservices.gserviceaccount.com"), fail},
		{"no role", "SWL-GCP-003", grant("", app), notRead},
		{"no member", "SWL-GCP-003", grant("roles/editor", ""), notRead},

		{"default account with a small role", "SWL-GCP-004", grant("roles/logging.logWriter", compute), pass},
		{"Compute Engine default account", "SWL-GCP-004", grant("roles/editor", compute), fail},
		{"App Engine default account", "SWL-GCP-004", grant("roles/editor", appEngine), fail},
		{"account that a person made", "SWL-GCP-004", grant("roles/editor", app), pass},
		{"service agent", "SWL-GCP-004", grant("roles/editor", agent), pass},
		{"person", "SWL-GCP-004", grant("roles/editor", "user:ada@example.com"), pass},
		{"no role on a default account", "SWL-GCP-004", grant("", compute), notRead},
		{"no member on a default account", "SWL-GCP-004", grant("roles/editor", ""), notRead},
	}
	types := map[string]string{}
	for _, rule := range googleRules {
		types[rule.id] = rule.typ
	}
	seen := map[string]map[string]bool{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inv := inventory.Inventory{Resources: []inventory.Resource{
				google("google_project", "projects/sample-project", map[string]string{"number": "123456789012"}),
				google(types[tc.rule], "x", tc.attrs),
			}}
			got := strings.Join(results(tc.rule, Grade(inv, allRead, googleNow)), ",")
			if got != tc.want {
				t.Fatalf("%s = %q, want %q", tc.rule, got, tc.want)
			}
		})
		if seen[tc.rule] == nil {
			seen[tc.rule] = map[string]bool{}
		}
		seen[tc.rule][tc.want] = true
	}
	// Each rule of the catalog has a grade function, and a pass, a fail, and a not-read test.
	doc, err := os.ReadFile(filepath.Join("..", "..", "standards", "gcp.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range standards.All() {
		if rule.Area != standards.AreaGCP {
			continue
		}
		if len(seen[rule.ID]) != 3 {
			t.Errorf("%s has the results %v", rule.ID, seen[rule.ID])
		}
		// The report gives the statement and the fix of the standards file.
		_, section, _ := strings.Cut(string(doc), "\n## "+rule.ID+"\n")
		_, statement, _ := strings.Cut(section, "- Statement: ")
		statement, _, _ = strings.Cut(statement, "\n")
		_, fix, _ := strings.Cut(section, "- Fix: ")
		fix, _, _ = strings.Cut(fix, "\n")
		if want := "Expected: " + statement + " Fix: " + fix; reasons[rule.ID] != want {
			t.Errorf("%s reason = %q, want %q", rule.ID, reasons[rule.ID], want)
		}
		delete(types, rule.ID)
	}
	if len(types) != 0 {
		t.Errorf("rules without a catalog line = %v", types)
	}
}

// Without the project number, the rule cannot tell which agent is the agent of the project.
func TestAgentWithoutTheProjectNumber(t *testing.T) {
	member := func(id string) inventory.Resource {
		return google("google_project_iam_member", id, map[string]string{"role": "roles/editor", "member": id})
	}
	inv := inventory.Inventory{Resources: []inventory.Resource{
		member("serviceAccount:123456789012@cloudservices.gserviceaccount.com"),
		member("serviceAccount:app@sample-project.iam.gserviceaccount.com"),
	}}
	got := Grade(inv, allRead, googleNow)
	if len(got) != 2 || got[0].Result != "not-read" || !strings.Contains(got[0].Reason, "project number") || got[1].Result != "" {
		t.Fatalf("findings = %+v", got)
	}
}

func TestGoogleTypeThatTheLastScanDidNotRead(t *testing.T) {
	project := google("google_project", "projects/sample-project", map[string]string{"number": "1"})
	oldKey := google("google_apikeys_key", "old", map[string]string{"api_targets": "[]"})
	all := []string{"SWL-GCP-001", "SWL-GCP-003", "SWL-GCP-004", "SWL-GCP-002"}
	tests := []struct {
		name      string
		resources []inventory.Resource
		read      map[string][]string
		want      []string
	}{
		{"each type read, and no resource found", []inventory.Resource{project}, allRead, nil},
		{"no scan of the project in the log", []inventory.Resource{project}, nil, all},
		{"each source failed in the first scan", nil, map[string][]string{"sample-project": nil}, all},
		{"API keys failed", []inventory.Resource{project}, map[string][]string{"sample-project": {"google_project_iam_member", "google_service_account_key"}}, all[:1]},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range Grade(inventory.Inventory{Resources: tc.resources}, tc.read, googleNow) {
				if f.Result != "not-read" || f.Resource != "google_project/projects/sample-project" || !strings.HasPrefix(f.Reason, "Not read: ") {
					t.Fatalf("finding = %+v", f)
				}
				got = append(got, f.Rule)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("rules = %v, want %v", got, tc.want)
			}
		})
	}
	// A resource of an earlier scan keeps its finding.
	got := Grade(inventory.Inventory{Resources: []inventory.Resource{project, oldKey}}, map[string][]string{"sample-project": {"google_project_iam_member", "google_service_account_key"}}, googleNow)
	if want := []string{"fail", "not-read"}; len(got) != 2 || !reflect.DeepEqual(results("SWL-GCP-001", got), want) {
		t.Fatalf("findings = %+v", got)
	}
	// A failure in one project does not change a different project.
	got = Grade(inventory.Inventory{}, map[string][]string{"sample-project": allRead["sample-project"], "other-project": nil}, googleNow)
	if len(got) != len(googleRules) || got[0].Resource != "google_project/projects/other-project" {
		t.Fatalf("findings = %+v", got)
	}
}

// An inventory with only AWS resources gives the same findings, with and without a scan of a project.
func TestGoogleRulesDoNotGradeAWS(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{{Type: "aws_vpc", ID: "v", Account: "123456789012"}}}
	want := Grade(inv, nil, time.Time{})
	for _, f := range want {
		if strings.HasPrefix(f.Rule, "SWL-GCP-") || f.Result != "" {
			t.Fatalf("finding = %+v", f)
		}
	}
	if got := Grade(inv, allRead, googleNow); !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %+v, want %+v", got, want)
	}
}
