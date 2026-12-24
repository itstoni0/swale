package projectiam_test

import (
	"testing"

	"github.com/itstoni0/swale/internal/projectiam"
)

func TestMemberID(t *testing.T) {
	condition := projectiam.Condition{Title: "until May", Expression: `request.time < timestamp("2026-05-01T00:00:00Z")`}
	for _, test := range []struct {
		member    string
		condition projectiam.Condition
		want      string
	}{
		{"user:Ada@Example.com", projectiam.Condition{}, "user:ada@example.com"},
		{"serviceAccount:reader@sample-project.iam.gserviceaccount.com", projectiam.Condition{}, "serviceAccount:reader@sample-project.iam.gserviceaccount.com"},
		{"deleted:user:Ada@Example.com?uid=12", projectiam.Condition{}, "deleted:user:ada@example.com?uid=12"},
		{"allUsers", projectiam.Condition{}, "allUsers"},
		{"iamMember:allAuthenticatedUsers", projectiam.Condition{}, "iamMember:allAuthenticatedUsers"},
		{"principal://iam.googleapis.com/locations/global/workforcePools/Pool/subject/Ada", projectiam.Condition{}, "principal://iam.googleapis.com/locations/global/workforcePools/Pool/subject/Ada"},
		{"deleted:principal://iam.googleapis.com/Pool", projectiam.Condition{}, "deleted:principal://iam.googleapis.com/Pool"},
		{"principalSet://iam.googleapis.com/Pool/*", projectiam.Condition{}, "principalSet://iam.googleapis.com/Pool/*"},
		{"principalHierarchy://iam.googleapis.com/Pool", projectiam.Condition{}, "principalHierarchy://iam.googleapis.com/Pool"},
		{"group:team@example.com", condition, `group:team@example.com/until May//request.time < timestamp("2026-05-01T00:00:00Z")`},
	} {
		if got := projectiam.MemberID("sample-project", "roles/viewer", test.member, test.condition); got != "sample-project/roles/viewer/"+test.want {
			t.Errorf("MemberID(%q) = %q", test.member, got)
		}
	}
}
