package managed_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/managed"
)

const (
	noUnits = `[]`
	oneUnit = `[{"type":"unit","path":"live/app"}]`

	// rootStateJSON is a local state file with an invented project.
	rootStateJSON = `{"version":4,"serial":1,"outputs":{"value":{"value":"output-secret"}},"resources":[
		{"mode":"managed","type":"google_firebase_project","name":"a","instances":[{"attributes":{"id":"projects/sample-project"}}]},
		{"mode":"data","type":"google_project","name":"b","instances":[{"attributes":{"id":"projects/sample-project"}}]}
	]}`
)

// markFiles writes files into a repository and marks one Firebase project and one Google Cloud project.
func markFiles(t *testing.T, find string, files map[string]string, resources ...inventory.Resource) ([]inventory.Resource, error) {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		writeFile(t, root, name, data, 0o600)
	}
	fake := &fakeRunner{out: map[string][]byte{
		commandKey(root, "terragrunt", "find", "--json"):                              []byte(find),
		commandKey(filepath.Join(root, "live", "app"), "terragrunt", "show", "-json"): []byte(`{"values":{}}`),
	}}
	got, err := managed.Mark(context.Background(), fake, root, inventory.Inventory{Resources: resources}, managed.Remote{})
	assertReadOnly(t, fake.calls)
	return got.Resources, err
}

var firebaseProject = inventory.Resource{Type: "google_firebase_project", ID: "projects/sample-project", Managed: inventory.StatusUnknown}

func TestPlainRootStateIsManaged(t *testing.T) {
	const code = "provider \"google-beta\" {\n}\n"
	for name, test := range map[string]struct {
		find  string
		files map[string]string
	}{
		"no backend":            {noUnits, map[string]string{"infra/firebase/main.tf": code, "infra/firebase/terraform.tfstate": rootStateJSON}},
		"repository is root":    {noUnits, map[string]string{"main.tf": "", "terraform.tfstate": rootStateJSON}},
		"beside a unit":         {oneUnit, map[string]string{"infra/main.tf": code, "infra/terraform.tfstate": rootStateJSON}},
		"workspace":             {noUnits, map[string]string{"a/terraform.tfstate.d/dev/terraform.tfstate": rootStateJSON}},
		"empty local backend":   {noUnits, map[string]string{"a/main.tf": "terraform {\n  backend \"local\" {}\n}\n", "a/terraform.tfstate": rootStateJSON}},
		"local backend path":    {oneUnit, map[string]string{"a/main.tf": "terraform {\n  backend \"local\" {\n    path = \"../state/a.json\"\n  }\n}\n", "state/a.json": rootStateJSON}},
		"local backend in JSON": {oneUnit, map[string]string{"a/main.tf.json": `{"terraform":[{"backend":{"local":{"path":"x.json"}}}]}`, "a/x.json": rootStateJSON}},
		"backend in a comment":  {noUnits, map[string]string{"a/main.tf": "terraform {\n  # backend \"s3\" { bucket = \"x\" }\n  /*\n  cloud {\n  }\n  */\n}\n", "a/terraform.tfstate": rootStateJSON}},
		"cloud in a resource":   {noUnits, map[string]string{"a/main.tf": "terraform {\n}\nresource \"sample\" \"a\" {\n  cloud {\n  }\n}\n", "a/terraform.tfstate": rootStateJSON}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := markFiles(t, test.find, test.files, firebaseProject, inventory.Resource{Type: "google_project", ID: "projects/sample-project"})
			if err != nil {
				t.Fatal(err)
			}
			if got[0].Managed != inventory.StatusManaged || got[1].Managed != inventory.StatusUnmanaged {
				t.Fatalf("status = %s, %s", got[0].Managed, got[1].Managed)
			}
		})
	}
}

func TestUnreadPlainRootIsNeverUnmanaged(t *testing.T) {
	const remote = "terraform {\n  required_version = \">= 1.8\"\n  backend \"gcs\" {\n    bucket = \"sample\"\n  }\n}\n"
	for name, test := range map[string]struct {
		find  string
		files map[string]string
		want  string
	}{
		"remote backend":               {noUnits, map[string]string{"a/main.tf": remote}, "backend gcs: Swale reads only the remote state of an s3 backend or a cloud block"},
		"remote backend beside a unit": {oneUnit, map[string]string{"a/main.tf": remote}, "backend gcs"},
		"old local file":               {oneUnit, map[string]string{"a/main.tf": remote, "a/terraform.tfstate": rootStateJSON}, "backend gcs"},
		"empty backend with a state":   {oneUnit, map[string]string{"a/main.tf": "terraform {\n  backend \"s3\" {}\n}\n", "a/terraform.tfstate": ""}, "backend s3"},
		"empty backend, no units":      {noUnits, map[string]string{"a/main.tf": "terraform {\n  backend \"s3\" {}\n}\n"}, "backend s3"},
		"block that does not end":      {noUnits, map[string]string{"a/main.tf": "terraform {\n  cloud {\n"}, "backend cloud"},
		"cloud":                        {oneUnit, map[string]string{"a/main.tofu": "terraform {\n  cloud {\n    organization = \"sample\"\n  }\n}\n"}, "backend cloud"},
		"cloud in JSON":                {oneUnit, map[string]string{"a/main.tf.json": `{"terraform":{"cloud":{}}}`}, "backend cloud"},
		"backend in JSON":              {oneUnit, map[string]string{"a/main.tofu.json": `{"terraform":{"backend":{"gcs":{"bucket":"sample"}}}}`}, "backend gcs"},
		"JSON that is not valid":       {noUnits, map[string]string{"a/main.tf.json": `{`}, "not valid"},
		"provider with no state":       {noUnits, map[string]string{"a/main.tf": "provider \"google\" {\n}\n"}, "no local state file exists"},
		"repository with no state":     {noUnits, map[string]string{"main.tf": ""}, "no local state file exists"},
		"absolute path":                {noUnits, map[string]string{"a/main.tf": "terraform {\n  backend \"local\" {\n    path = \"/x\"\n  }\n}\n"}, "leaves the repository"},
		"path outside":                 {noUnits, map[string]string{"a/main.tf": "terraform {\n  backend \"local\" {\n    path = \"../../x\"\n  }\n}\n"}, "leaves the repository"},
		"empty file":                   {noUnits, map[string]string{"a/terraform.tfstate": ""}, "version 4"},
		"old version":                  {noUnits, map[string]string{"a/terraform.tfstate": `{"version":3,"resources":[]}`}, "version 4"},
		"encrypted":                    {noUnits, map[string]string{"a/terraform.tfstate": `{"version":4,"encrypted_data":"state-secret"}`}, "version 4"},
		"old attributes":               {noUnits, map[string]string{"a/terraform.tfstate": `{"version":4,"resources":[{"mode":"managed","type":"x","instances":[{"attributes_flat":{"id":"state-secret"}}]}]}`}, "version 4"},
		"directory":                    {noUnits, map[string]string{"a/terraform.tfstate/x": ""}, "is a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := markFiles(t, test.find, test.files, firebaseProject)
			var unread *managed.UnreadError
			if !errors.As(err, &unread) || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("error = %v", err)
			}
			root := "a"
			if _, ok := test.files["main.tf"]; ok {
				root = "."
			}
			if !slices.Equal(unread.Units, []string{root}) || !slices.Equal(unread.Roots, unread.Units) {
				t.Fatalf("unread = %q, %q", unread.Units, unread.Roots)
			}
			if got[0].Managed != inventory.StatusUnknown {
				t.Fatalf("status = %s", got[0].Managed)
			}
		})
	}
}

// TestModulesAreNotRoots covers directories that hold no state of their own.
func TestModulesAreNotRoots(t *testing.T) {
	for name, test := range map[string]struct {
		find  string
		files map[string]string
	}{
		"module":                 {noUnits, map[string]string{"modules/a/main.tf": "resource \"sample\" \"a\" {\n}\n", "README.md": "x"}},
		"JSON module":            {oneUnit, map[string]string{"modules/a/main.tf.json": `{"terraform":{"required_version":">= 1.8"}}`, "modules/b/main.tf.json": `{`}},
		"module with a backend":  {oneUnit, map[string]string{"modules/a/main.tf": "terraform {\n  backend \"s3\" {\n    # Terragrunt gives the settings.\n  } \n}\n"}},
		"JSON backend":           {oneUnit, map[string]string{"modules/a/main.tf.json": `{"terraform":{"backend":{"s3":{}}}}`}},
		"module with a provider": {oneUnit, map[string]string{"modules/a/main.tf": "provider \"google\" {\n}\n"}},
		"unit":                   {oneUnit, map[string]string{"live/app/main.tf": "", "live/app/terraform.tfstate": "x"}},
		"caches":                 {noUnits, map[string]string{".terraform/terraform.tfstate": "x", "a/.terragrunt-cache/terraform.tfstate": "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := markFiles(t, test.find, test.files, firebaseProject)
			if err != nil || got[0].Managed != inventory.StatusUnmanaged {
				t.Fatalf("Mark = %+v, %v", got, err)
			}
		})
	}
}

func TestFindRootsReportsAnUnreadableEntry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read each file")
	}
	for name, find := range map[string]string{"a/main.tf": noUnits, "a": noUnits, "live/app": oneUnit} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, "a/main.tf", "", 0o600)
			writeFile(t, root, "live/app/terragrunt.hcl", "", 0o600)
			path := filepath.Join(root, name)
			if err := os.Chmod(path, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
			fake := &fakeRunner{out: map[string][]byte{commandKey(root, "terragrunt", "find", "--json"): []byte(find)}}
			got, err := managed.Mark(context.Background(), fake, root, inventory.Inventory{Resources: []inventory.Resource{firebaseProject}}, managed.Remote{})
			if !errors.Is(err, managed.ErrStateUnread) || got.Resources[0].Managed != inventory.StatusUnknown {
				t.Fatalf("Mark = %+v, %v", got.Resources, err)
			}
		})
	}
}

// TestGoogleStateIDs holds the ID that the google-beta provider writes for each type.
func TestGoogleStateIDs(t *testing.T) {
	const account = "projects/sample-project/serviceAccounts/reader@sample-project.iam.gserviceaccount.com"
	for _, test := range []struct{ typ, id, stateType, attributes string }{
		{"google_firebase_project", "projects/sample-project", "", `"id":"projects/sample-project"`},
		{"google_firebase_android_app", "projects/sample-project/androidApps/1:23:android:4", "", `"id":"projects/sample-project/androidApps/1:23:android:4"`},
		{"google_firebase_apple_app", "projects/sample-project/iosApps/1:23:ios:4", "", `"id":"projects/sample-project/iosApps/1:23:ios:4"`},
		{"google_apikeys_key", "projects/sample-project/locations/global/keys/android", "", `"id":"projects/sample-project/locations/global/keys/android","key_string":"state-secret"`},
		{"google_service_account", account, "", `"id":"` + account + `"`},
		{"google_service_account_key", account + "/keys/ab12", "", `"id":"` + account + `/keys/ab12","private_key":"state-secret"`},
		{"google_service_account_key", account + "/keys/ab12", "", `"id":"projects/-/serviceAccounts/reader@sample-project.iam.gserviceaccount.com/keys/ab12"`},
		{"google_project_iam_custom_role", "projects/sample-project/roles/reader", "", `"id":"projects/sample-project/roles/reader"`},
		{"google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com", "", `"id":"sample-project/roles/viewer/user:ada@example.com"`},
		{"google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com", "", `"id":"projects/sample-project/roles/viewer/user:ada@example.com"`},
		{"google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com/May//true", "", `"id":"sample-project/roles/viewer/user:ada@example.com/May//true"`},
		{"google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com", "google_project_iam_binding", `"id":"sample-project/roles/viewer","project":"sample-project","role":"roles/viewer","members":["user:Ada@example.com"],"condition":[]`},
		{"google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com/May/d/true", "google_project_iam_binding", `"id":"x","project":"projects/sample-project","role":"roles/viewer","members":["user:ada@example.com"],"condition":[{"title":"May","description":"d","expression":"true"}]`},
		{"google_project_iam_member", "sample-project/roles/viewer/user:ada@example.com/May//true", "google_project_iam_policy", `"id":"sample-project","project":"sample-project","policy_data":"{\"bindings\":[{\"role\":\"roles/viewer\",\"members\":[\"user:ada@example.com\"],\"condition\":{\"title\":\"May\",\"expression\":\"true\"}}]}"`},
	} {
		stateType := test.typ
		if test.stateType != "" {
			stateType = test.stateType
		}
		state := `{"version":4,"resources":[{"mode":"managed","type":"` + stateType + `","instances":[{"attributes":{` + test.attributes + `}}]}]}`
		// The second resource has a different ID, and the third resource has a different type.
		got, err := markFiles(t, noUnits, map[string]string{"a/terraform.tfstate": state},
			inventory.Resource{Type: test.typ, ID: test.id}, inventory.Resource{Type: test.typ, ID: test.id + "x"}, inventory.Resource{Type: "google_other", ID: test.id})
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Managed != inventory.StatusManaged || got[1].Managed != inventory.StatusUnmanaged || got[2].Managed != inventory.StatusUnmanaged {
			t.Errorf("%s in state as %s = %s, %s, %s", test.id, test.attributes, got[0].Managed, got[1].Managed, got[2].Managed)
		}
	}
}

// TestUnknownMemberForm makes sure that a binding with a different form is not an error.
func TestUnknownMemberForm(t *testing.T) {
	state := `{"version":4,"resources":[
		{"mode":"managed","type":"google_project_iam_binding","instances":[{"attributes":{"members":"x"}}]},
		{"mode":"managed","type":"google_project_iam_policy","instances":[{"attributes":{"policy_data":null}}]}]}`
	got, err := markFiles(t, noUnits, map[string]string{"a/terraform.tfstate": state}, inventory.Resource{Type: "google_project_iam_member", ID: "sample-project/roles/viewer/user:ada@example.com"})
	if err != nil || got[0].Managed != inventory.StatusUnmanaged {
		t.Fatalf("Mark = %+v, %v", got, err)
	}
}
