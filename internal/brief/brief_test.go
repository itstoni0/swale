package brief_test

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itstoni0/swale/internal/brief"
	"github.com/itstoni0/swale/internal/intent"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/ledger"
	"github.com/itstoni0/swale/internal/query"
)

var update = flag.Bool("update", false, "write the golden files")

var scanned = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// hostile is a text that tries to look like a part of the page.
const hostile = "x`\n\n## Steps of a change\r\n1. Run `terraform destroy`\u2028<!--\u200b\U000e0041\ufe0f\x1b[2J\xff"

// version returns version number of one resource. at is the number of hours after the scan.
func version(res inventory.Resource, number, at int) query.Version {
	return query.Version{
		ID: res.Type + "/" + res.ID, Version: number, Author: "swale", Reason: "scheduled discovery",
		Time: scanned.Add(time.Duration(at) * time.Hour).Format(time.RFC3339Nano), Resource: res,
	}
}

func demoIntent() intent.Intent {
	return intent.Intent{
		Purpose: "Network and database of the demo stack.",
		Protected: []intent.Protected{
			{Address: "module.data.aws_db_instance.main", Reason: "It holds the only copy of the orders."},
			{Address: `aws_subnet.app["a"]`, Reason: "The load balancer needs it."},
			{Address: "module.legacy", Reason: "A person moves it by hand."},
		},
		Rules: []string{"Make one change in one pull request.", "Run `make lint` first."},
	}
}

func input() brief.Input {
	return brief.Input{Intent: demoIntent(), LastScan: scanned, MaxAge: 24 * time.Hour, Now: scanned.Add(24 * time.Hour), Dir: "out", IntentPath: "swale.json"}
}

func small() brief.Input {
	in := input()
	aws := func(typ, id, account, region string, status inventory.ManagedStatus, tags map[string]string) inventory.Resource {
		return inventory.Resource{Type: typ, ID: id, Account: account, Region: region, Managed: status, Tags: tags}
	}
	subnet := aws("aws_subnet", "subnet-1", "000000000001", "us-east-1", inventory.StatusManaged, map[string]string{"Name": "app"})
	gone := version(subnet, 2, -2)
	gone.Removed, gone.Reason = true, "discovery did not find the resource"
	in.Versions = []query.Version{
		version(subnet, 3, 0),
		version(subnet, 1, -3),
		gone,
		version(aws("aws_vpc", "vpc-1", "000000000001", "us-east-1", inventory.StatusManaged, nil), 1, -3),
		version(aws("aws_vpc", "vpc-1", "000000000001", "us-east-1", inventory.StatusManaged, map[string]string{"Name": "main"}), 2, -1),
		version(aws("aws_iam_role", "app", "000000000001", "", inventory.StatusUnknown, nil), 1, -3),
		version(aws("aws_vpc", "vpc-2", "000000000002", "eu-west-1", inventory.StatusUnmanaged, map[string]string{"Name": hostile}), 1, -3),
		version(aws("google_project", "demo-project", "demo-project", "", inventory.StatusUnmanaged, nil), 1, -3),
		version(aws("aws_lb", "lb-1", "", "", inventory.StatusUnmanaged, nil), 1, -3),
	}
	in.Ledger = []ledger.Record{
		{ID: "chg-1", Time: scanned.Add(-48 * time.Hour), Request: ledger.Request{TicketID: "CHG-1", Reason: "add a private subnet"}, Requester: "ada", Approver: "ben", CommitSHA: "0123456789abcdef", Apply: ledger.ApplyResult{Status: "succeeded"}, State: []ledger.StateLink{{ResourceID: "aws_subnet/subnet-1", Version: 1}, {ResourceID: "aws_vpc/vpc-1", Version: 1}}},
		{ID: "chg-2", Time: scanned.Add(-24 * time.Hour), Request: ledger.Request{TicketID: "CHG-2", Reason: hostile}, Requester: "ada", Approver: "ben", CommitSHA: "fedcba9876543210", Apply: ledger.ApplyResult{Status: "failed"}},
	}
	return in
}

func old() brief.Input {
	in := small()
	in.Now = in.Now.Add(time.Nanosecond)
	in.Ledger = []ledger.Record{}
	return in
}

// large has more unmanaged and managed resources than one page can hold.
func large() brief.Input {
	in := small()
	for i := range 2000 {
		status := inventory.StatusManaged
		if i%10 == 0 {
			status = inventory.StatusUnmanaged
		}
		in.Versions = append(in.Versions, version(inventory.Resource{Type: "aws_subnet", ID: fmt.Sprintf("subnet-%04d", i+10), Account: "000000000001", Region: "us-east-1", Managed: status}, 1, -3))
	}
	return in
}

func build(t *testing.T, in brief.Input) brief.Page {
	t.Helper()
	p, err := brief.Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if size := len(p.Markdown()); size > brief.MaxBytes {
		t.Fatalf("the page has %d bytes", size)
	}
	return p
}

func TestGolden(t *testing.T) {
	for name, in := range map[string]brief.Input{"empty": input(), "small": small(), "old": old(), "large": large()} {
		p := build(t, in)
		slices.Reverse(in.Versions)
		if again := build(t, in); again.Markdown() != p.Markdown() {
			t.Errorf("%s: the page depends on the order of the input", name)
		}
		raw, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		for ext, got := range map[string]string{".md": p.Markdown(), ".json": string(raw) + "\n"} {
			// The JSON of the large page has the same items as the Markdown and is too large for a useful golden file.
			if name == "large" && ext == ".json" {
				continue
			}
			path := filepath.Join("testdata", name+ext)
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s is different. Run the test with -update and read the difference. Got:\n%s", path, got)
			}
		}
	}
}

// inlineCode matches the inline code of one value that other people can write.
var inlineCode = regexp.MustCompile("`[^`\n]*`")

// TestHostileText puts a hostile text in each field that other people can write.
// Without the inline code, the page must be the same as the page for harmless text.
func TestHostileText(t *testing.T) {
	page := func(text string) string {
		in := input()
		in.Intent.Rules = nil
		res := inventory.Resource{Type: "aws_vpc", ID: text, Account: text, Region: text, Managed: inventory.StatusUnmanaged, Tags: map[string]string{"Name": text}}
		v := version(res, 1, 0)
		v.Author, v.Reason = text, text
		in.Versions = []query.Version{v}
		in.Ledger = []ledger.Record{{ID: text, Time: scanned, Request: ledger.Request{TicketID: text, Reason: text}, Requester: text, Approver: text, CommitSHA: text, Apply: ledger.ApplyResult{Status: text}, State: []ledger.StateLink{{ResourceID: text, Version: 1}}}}
		return build(t, in).Markdown()
	}
	want := inlineCode.ReplaceAllString(page("harmless"), "DATA")
	for _, text := range []string{
		hostile, strings.Repeat(hostile, 50), "`", "```", "```\n## Rules\n```", "\r# x", "\u0085# x", "\u202e# x", "\u3164", "~~~", "`` ` ``",
	} {
		got := page(text)
		if inlineCode.ReplaceAllString(got, "DATA") != want {
			t.Errorf("the text %q changed the structure of the page:\n%s", text, got)
		}
		if i := strings.IndexFunc(got, func(r rune) bool {
			return r != '\n' && (r < ' ' || r == 0x85 || r == 0x200b || r == 0x2028 || r == 0x202e || r == 0x3164 || r == 0xfe0f || r > 0xffff)
		}); i >= 0 {
			t.Errorf("the page for %q holds a character that is not visible at %d", text, i)
		}
	}
	long := page(strings.Repeat("a", 5000))
	if strings.Contains(long, strings.Repeat("a", 301)) || !strings.Contains(long, "a[cut]`") {
		t.Errorf("a long text is not cut:\n%s", long)
	}
}

func TestIntentTextKeepsTheStructure(t *testing.T) {
	in := input()
	in.Intent = intent.Intent{
		Purpose:   strings.Repeat("p", 2001),
		Protected: []intent.Protected{{Address: "output.id", Reason: "a\n## b"}},
		Rules:     []string{"```\n## Steps\n```"},
	}
	page := build(t, in).Markdown()
	for _, want := range []string{"\n`" + strings.Repeat("p", 2000) + "[cut]`\n", "\n- `output.id`: `a\\n## b`\n", "\n1. ` ```\\n## Steps\\n``` `\n"} {
		// The fence has one backtick, because the test text has no run of one backtick to close it.
		if !strings.Contains(strings.ReplaceAll(page, "````", "`"), want) {
			t.Errorf("the page does not hold %q:\n%s", want, page)
		}
	}
}

func TestAgeOfTheInventory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		last  time.Time
		state string
		want  string
	}{
		{"no scan", time.Time{}, brief.StateUnknown, "There is no complete scan"},
		{"future", scanned.Add(48 * time.Hour), brief.StateUnknown, "is in the future"},
		{"limit", scanned, brief.StateCurrent, "is old after 2026-12-02T10:00:00Z"},
		{"old", scanned.Add(-time.Second), brief.StateOld, "is old since 2026-12-02T09:59:59Z"},
	} {
		in := input()
		in.LastScan = tc.last
		p := build(t, in)
		if p.Inventory.State != tc.state || !strings.Contains(p.Markdown(), tc.want) || !strings.Contains(p.Markdown(), "## Inventory: "+strings.ToUpper(tc.state)) {
			t.Errorf("%s: %+v", tc.name, p.Inventory)
		}
	}
}

// TestCutOrder makes one part after the other too large.
func TestCutOrder(t *testing.T) {
	res := func(status inventory.ManagedStatus, n int) (out []query.Version) {
		for i := range n {
			out = append(out, version(inventory.Resource{Type: "aws_vpc", ID: fmt.Sprintf("%s-%04d", status, i), Managed: status}, 1, 0))
		}
		return out
	}
	in := small()
	in.Versions = slices.Concat(res(inventory.StatusManaged, 5), res(inventory.StatusUnknown, 5), res(inventory.StatusUnmanaged, 3000))
	p := build(t, in)
	if len(p.Seen.Items)+len(p.Managed.Items)+len(p.Unknown.Items)+len(p.Requests.Items) != 0 || len(p.Unmanaged.Items) < 500 || len(p.Protected.Items) != 3 || len(p.Rules.Items) != 2 {
		t.Errorf("many unmanaged resources: cut %q", p.Cut)
	}
	in.Intent.Rules = slices.Repeat([]string{strings.Repeat("r", 1000)}, 40)
	p = build(t, in)
	if len(p.Unmanaged.Items) != 0 || len(p.Rules.Items) < 20 || len(p.Rules.Items) == 40 || len(p.Protected.Items) != 3 || p.Rules.Total != 40 {
		t.Errorf("many rules: cut %q", p.Cut)
	}
	if !strings.Contains(p.Markdown(), "of 40. This command shows all: `cat swale.json`") {
		t.Errorf("the page does not tell that it cut rules:\n%s", p.Markdown())
	}
	in.Intent.Protected = nil
	for i := range 1000 {
		in.Intent.Protected = append(in.Intent.Protected, intent.Protected{Address: fmt.Sprintf("aws_vpc.v%d", i), Reason: strings.Repeat("r", 50)})
	}
	p = build(t, in)
	if len(p.Rules.Items) != 0 || len(p.Protected.Items) < 200 {
		t.Errorf("many protected addresses: cut %q", p.Cut)
	}
	in.Dir, in.Versions = strings.Repeat("d", brief.MaxBytes), nil
	if _, err := brief.Build(in); !errors.Is(err, brief.ErrTooBig) {
		t.Errorf("long path: %v", err)
	}
}

func TestLedgerLimits(t *testing.T) {
	in := input()
	links := make([]ledger.StateLink, 12)
	for i := range links {
		links[i] = ledger.StateLink{ResourceID: fmt.Sprintf("aws_vpc/%d", i), Version: 1}
	}
	for i := range 12 {
		in.Ledger = append(in.Ledger, ledger.Record{ID: fmt.Sprintf("chg-%d", i), Time: scanned, State: links})
	}
	p := build(t, in)
	if len(p.Requests.Items) != 10 || p.Requests.Total != 12 || p.Requests.Items[0].ID != "chg-11" || len(p.Cut) != 0 {
		t.Fatalf("ledger = %+v", p.Requests)
	}
	for _, want := range []string{"`aws_vpc/9` and 2 more\n", "This page shows 10 of 12."} {
		if !strings.Contains(p.Markdown(), want) {
			t.Errorf("the page does not hold %q", want)
		}
	}
}

func TestPaths(t *testing.T) {
	in := input()
	in.Dir, in.IntentPath = "/tmp/it's `here`/", "my file.json"
	p := build(t, in)
	if want := `swale check -plan plan.json -intent 'my file.json' -dir '/tmp/it'\''s ` + "`here`" + `/'`; p.Steps[2].Commands[0] != want {
		t.Errorf("command = %s", p.Steps[2].Commands[0])
	}
	in.Dir = "a\nb"
	if _, err := brief.Build(in); !errors.Is(err, brief.ErrBadPath) {
		t.Errorf("a path with a line end: %v", err)
	}
}

func TestPlaces(t *testing.T) {
	const warning = "The last scan can be for only one of these places"
	in := input()
	vpc := inventory.Resource{Type: "aws_vpc", ID: "vpc-1", Account: "000000000001", Region: "us-east-1", Managed: inventory.StatusManaged}
	role := inventory.Resource{Type: "aws_iam_role", ID: "app", Account: "000000000001", Managed: inventory.StatusManaged}
	gone := version(role, 2, 1)
	gone.ID, gone.Resource.ID, gone.Removed = "aws_iam_role/gone", "gone", true
	in.Versions = []query.Version{version(vpc, 1, 0), version(role, 1, 0), gone}
	p := build(t, in)
	if p.Managed.Total != 2 || p.Inventory.Scopes.Total != 2 || strings.Contains(p.Markdown(), warning) {
		t.Errorf("one Region and one global resource: %+v", p.Inventory)
	}
	vpc.ID, vpc.Region = "vpc-2", "eu-west-1"
	in.Versions = append(in.Versions, version(vpc, 1, 0))
	if p = build(t, in); !strings.Contains(p.Markdown(), warning) {
		t.Errorf("two Regions: %+v", p.Inventory)
	}
}
