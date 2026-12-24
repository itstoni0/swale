package standards_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/discover/gcp"
	"github.com/itstoni0/swale/internal/discover/iam"
	"github.com/itstoni0/swale/internal/discover/network"
	"github.com/itstoni0/swale/internal/discover/rds"
	"github.com/itstoni0/swale/internal/discover/s3"
	"github.com/itstoni0/swale/internal/standards"
)

// These patterns keep the rule text and the inventory keys stable.
var (
	keyPattern   = regexp.MustCompile(`^[a-z]+(_(N|[a-z]+))*$`)
	benchPattern = regexp.MustCompile(`^CIS AWS Foundations Benchmark v5\.0\.0, control [0-9]+(\.[0-9]+)+, https://www\.cisecurity\.org/benchmark/amazon_web_services$`)
	bannedWords  = regexp.MustCompile(`\bPCI\b|\bSOC2\b|\bSOC 2\b`)
)

// discoverFiles maps an inventory type to the file that stores its attributes.
var discoverFiles = map[string]string{
	network.TypeVPC:             "internal/discover/network/network.go",
	network.TypeSubnet:          "internal/discover/network/network.go",
	network.TypeRouteTable:      "internal/discover/network/network.go",
	network.TypeInternetGateway: "internal/discover/network/network.go",
	network.TypeNATGateway:      "internal/discover/network/network.go",
	network.TypeSecurityGroup:   "internal/discover/network/network.go",
	s3.TypeBucket:               "internal/discover/s3/discover.go",
	iam.TypeRole:                "internal/discover/iam/discover.go",
	ecs.TypeCluster:             "internal/discover/ecs/discover.go",
	ecs.TypeService:             "internal/discover/ecs/discover.go",
	ecs.TypeTaskDefinition:      "internal/discover/ecs/discover.go",
	alb.TypeLoadBalancer:        "internal/discover/alb/discover.go",
	alb.TypeListener:            "internal/discover/alb/discover.go",
	alb.TypeTargetGroup:         "internal/discover/alb/discover.go",
	rds.TypeDBInstance:          "internal/discover/rds/discover.go",
	rds.TypeDBSubnetGroup:       "internal/discover/rds/discover.go",

	// The account public access block is an account setting that S3 discovery stores.
	s3.TypeAccountPublicAccessBlock: "internal/discover/s3/discover.go",

	gcp.TypeProject:           "internal/discover/gcp/discover.go",
	gcp.TypeAPIKey:            "internal/discover/gcp/keys.go",
	gcp.TypeServiceAccountKey: "internal/discover/gcp/iam.go",
	gcp.TypeIAMMember:         "internal/discover/gcp/iam.go",
}

// linkRelations are the inventory link relations that discovery stores.
var linkRelations = map[string]struct{}{
	network.RelationMemberOf: {},
	network.RelationUses:     {},
}

// resourceFields are the resource fields a rule may read outside the attribute map.
var resourceFields = map[string]struct{}{
	"id":      {},
	"arn":     {},
	"account": {},
}

// wordLimit is the maximum word count for a rule field.
var wordLimit = map[string]int{
	"Statement": 20,
	"Reason":    25,
	"Fix":       25,
	"Pass":      25,
	"Fail":      25,
	"Skip":      25,
	"Note":      25,
	"Not read":  25,
}

// minRulesPerArea is the smallest rule count for an AWS area.
const minRulesPerArea = 5

type docRule struct {
	id        string
	area      string
	severity  string
	statement string
	reason    string
	source    string
	fix       string
	resources []docRes
}

type docRes struct {
	typ    string
	attrs  []string
	fields []string
	links  []docLink
}

type docLink struct {
	relation string
	target   string
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func TestCatalogMatchesTheStandards(t *testing.T) {
	problems := auditRepo(moduleRoot(t), standards.All())
	if len(problems) > 0 {
		t.Fatalf("standards audit failed:\n%s", strings.Join(problems, "\n"))
	}
}

func TestAllReturnsACopy(t *testing.T) {
	first := standards.All()
	if len(first) == 0 {
		t.Fatal("the catalog is empty")
	}
	id := first[0].ID
	first[0].ID = "changed"
	second := standards.All()
	if second[0].ID != id {
		t.Fatalf("All returned a shared rule, got %s", second[0].ID)
	}
}

func TestLookup(t *testing.T) {
	if _, ok := standards.Lookup(""); ok {
		t.Fatal("an empty ID matched a rule")
	}
	if _, ok := standards.Lookup("SWL-NET-999"); ok {
		t.Fatal("an unknown ID matched a rule")
	}
	rule, ok := standards.Lookup("SWL-S3-001")
	if !ok {
		t.Fatal("SWL-S3-001 is absent")
	}
	if rule.Area != standards.AreaS3 || rule.Severity != standards.Critical {
		t.Fatalf("lookup area %s severity %s", rule.Area, rule.Severity)
	}
}

func TestAreaCodes(t *testing.T) {
	seen := map[string]struct{}{}
	for _, area := range standards.Areas() {
		code, ok := area.Code()
		if !ok || code == "" {
			t.Fatalf("area %s has no code", area)
		}
		if _, dup := seen[code]; dup {
			t.Fatalf("area code %s is used twice", code)
		}
		seen[code] = struct{}{}
	}
	if _, ok := standards.Area("nope").Code(); ok {
		t.Fatal("an unknown area returned a code")
	}
}

func TestReturnedSlicesAreCopies(t *testing.T) {
	areas := standards.Areas()
	areas[0] = "changed"
	if standards.Areas()[0] != standards.AreaNetwork {
		t.Fatal("Areas returned a shared slice")
	}
	ranks := standards.Severities()
	ranks[0] = "changed"
	if standards.Severities()[0] != standards.Critical {
		t.Fatal("Severities returned a shared slice")
	}
}

func TestKeySupported(t *testing.T) {
	root := moduleRoot(t)
	file := "internal/discover/s3/discover.go"
	if !keySupported(root, file, "versioning") {
		t.Fatal("versioning did not match the S3 discover file")
	}
	if !keySupported(root, file, "encryption_N_algorithm") {
		t.Fatal("the encryption pattern did not match the S3 discover file")
	}
	if keySupported(root, file, "not_a_real_key") {
		t.Fatal("an unknown key matched the S3 discover file")
	}
	if keySupported(root, "internal/discover/s3/missing.go", "versioning") {
		t.Fatal("a missing discover file matched a key")
	}
}

func TestParseAcceptsLowSeverity(t *testing.T) {
	body := sampleFile("S3", "001", string(standards.Low))
	rules, problems := parseArea(standards.AreaS3, body)
	if len(problems) > 0 {
		t.Fatalf("a low rule was rejected:\n%s", strings.Join(problems, "\n"))
	}
	if len(rules) != 1 || rules[0].severity != string(standards.Low) {
		t.Fatalf("parsed %#v", rules)
	}
}

func TestParseRejectsBadText(t *testing.T) {
	base := sampleFile("S3", "001", "high")
	longStatement := "One two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty twentyone."
	em := string(rune(0x2014))
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "missing statement", body: strings.Replace(base, "- Statement: A bucket blocks all public access.\n", "", 1), want: "Statement"},
		{name: "bad severity", body: strings.Replace(base, "high", "urgent", 1), want: "severity"},
		{name: "heading mismatch", body: strings.Replace(base, "- ID: SWL-S3-001", "- ID: SWL-S3-002", 1), want: "heading"},
		{name: "http source", body: strings.Replace(base, "https://", "http://", 1), want: "https"},
		{name: "long statement", body: strings.Replace(base, "A bucket blocks all public access.", longStatement, 1), want: "20 words"},
		{name: "em dash", body: strings.Replace(base, "access.", "access"+em+".", 1), want: "em dash"},
		{name: "banned word", body: strings.Replace(base, "A bucket blocks all public access.", "A bucket meets the PCI rule.", 1), want: "banned"},
		{name: "no check", body: strings.Replace(base, "### Check\n", "", 1), want: "check section"},
		{name: "no pass", body: strings.Replace(base, "- Pass: The value is Enabled.\n", "", 1), want: "Pass"},
		{name: "unknown type", body: strings.Replace(base, "aws_s3_bucket", "aws_lambda", 1), want: "aws_lambda"},
		{name: "attribute first", body: strings.Replace(base, "- Resource type: aws_s3_bucket\n- Attribute keys: versioning\n", "- Attribute keys: versioning\n", 1), want: "resource type"},
		{name: "bad key shape", body: strings.Replace(base, "versioning", "Versioning", 1), want: "attribute key"},
		{name: "bad link", body: base + "- Link relation: contains\n- Link target type: aws_vpc\n", want: "relation"},
		{name: "link without target", body: strings.Replace(base, "- Pass:", "- Link relation: member_of\n- Pass:", 1), want: "target type"},
		{name: "bad field", body: strings.Replace(base, "- Pass:", "- Resource field: tags\n- Pass:", 1), want: "resource field"},
		{name: "bad benchmark", body: strings.Replace(base, "- Source: https://example.com/standards\n", "- Source: https://example.com/standards\n- Benchmark: copied control text\n", 1), want: "benchmark"},
		{name: "gap", body: base + "\n" + sampleRule("S3", "003", "high"), want: "SWL-S3-002"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := parseArea(standards.AreaS3, tc.body)
			if !containsProblem(problems, tc.want) {
				t.Fatalf("want %q in:\n%s", tc.want, strings.Join(problems, "\n"))
			}
		})
	}
}

func TestParseGoogleCloudRule(t *testing.T) {
	good := strings.NewReplacer(
		"- Source: https://example.com/standards\n", "- Source: https://example.com/standards\n- Fix: Add a restriction.\n",
		"- Fail: The key is absent.\n", "- Fail: The list is empty.\n- Not read: The key is absent.\n",
		"aws_s3_bucket", gcp.TypeAPIKey, "versioning", "api_targets",
	).Replace(sampleFile("GCP", "001", "high"))
	if _, problems := parseArea(standards.AreaGCP, good); len(problems) > 0 {
		t.Fatalf("a good rule was rejected:\n%s", strings.Join(problems, "\n"))
	}
	good = strings.TrimPrefix(good, "# Sample\n\n")
	third := strings.ReplaceAll(good, "SWL-GCP-001", "SWL-GCP-003")
	if _, problems := parseArea(standards.AreaGCP, good+third); len(problems) > 0 {
		t.Fatalf("a gap was rejected:\n%s", strings.Join(problems, "\n"))
	}
	for _, text := range []string{third + good, good + good} {
		if _, problems := parseArea(standards.AreaGCP, text); !containsProblem(problems, "not in order") {
			t.Fatalf("IDs out of order were accepted: %v", problems)
		}
	}
	for line, want := range map[string]string{"- Fix: Add a restriction.\n": "no Fix field", "- Not read: The key is absent.\n": "no Not read line"} {
		_, problems := parseArea(standards.AreaGCP, strings.Replace(good, line, "", 1))
		if !containsProblem(problems, want) {
			t.Fatalf("want %q in:\n%s", want, strings.Join(problems, "\n"))
		}
	}
}

func TestDirectoryNames(t *testing.T) {
	allowed := allowedStandardFiles()
	if problems := unexpectedNames([]string{"README.md", "network.md", "extra.md"}, allowed); len(problems) == 0 {
		t.Fatal("an extra file was accepted")
	}
	if problems := unexpectedNames([]string{"README.md"}, allowed); !containsProblem(problems, "s3.md") {
		t.Fatal("a missing area file was accepted")
	}
}

func auditRepo(root string, catalog []standards.Rule) []string {
	var problems []string
	problems = append(problems, catalogProblems(catalog)...)
	dir := filepath.Join(root, "standards")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return append(problems, err.Error())
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	problems = append(problems, unexpectedNames(names, allowedStandardFiles())...)
	readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		problems = append(problems, err.Error())
	} else {
		problems = append(problems, readmeProblems(string(readme))...)
		problems = append(problems, proseProblems("standards/README.md", string(readme))...)
	}
	var parsed []docRule
	for _, area := range standards.Areas() {
		name := string(area) + ".md"
		text, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		problems = append(problems, proseProblems("standards/"+name, string(text))...)
		rules, parseErrs := parseArea(area, string(text))
		problems = append(problems, parseErrs...)
		if area != standards.AreaGCP && len(rules) < minRulesPerArea {
			problems = append(problems, fmt.Sprintf("the %s area has %d rules and each area has at least %d rules", area, len(rules), minRulesPerArea))
		}
		parsed = append(parsed, rules...)
		problems = append(problems, keyProblems(root, rules)...)
	}
	problems = append(problems, matchProblems(parsed, catalog)...)
	return problems
}

func catalogProblems(catalog []standards.Rule) []string {
	var problems []string
	seen := map[string]struct{}{}
	for _, rule := range catalog {
		if _, ok := seen[rule.ID]; ok {
			problems = append(problems, "the Go catalog repeats "+rule.ID)
		}
		seen[rule.ID] = struct{}{}
		code, ok := rule.Area.Code()
		if !ok || !strings.HasPrefix(rule.ID, "SWL-"+code+"-") {
			problems = append(problems, "the Go ID "+rule.ID+" does not match area "+string(rule.Area))
		}
		if !knownSeverity(rule.Severity) {
			problems = append(problems, "the Go severity for "+rule.ID+" is unknown")
		}
	}
	return problems
}

func allowedStandardFiles() map[string]struct{} {
	allowed := map[string]struct{}{"README.md": {}}
	for _, area := range standards.Areas() {
		allowed[string(area)+".md"] = struct{}{}
	}
	return allowed
}

func unexpectedNames(names []string, allowed map[string]struct{}) []string {
	var problems []string
	seen := map[string]struct{}{}
	for _, name := range names {
		seen[name] = struct{}{}
		if _, ok := allowed[name]; !ok {
			problems = append(problems, "the standards directory has an extra file "+name)
		}
	}
	for name := range allowed {
		if _, ok := seen[name]; !ok {
			problems = append(problems, "the standards directory has no "+name)
		}
	}
	return problems
}

func readmeProblems(text string) []string {
	var problems []string
	for _, token := range []string{"SWL-AREA-NNN", "SWL-S3-001", "internal/standards", "positive integer", "member_of", "uses"} {
		if !strings.Contains(text, token) {
			problems = append(problems, "the standards README does not explain "+token)
		}
	}
	section := sectionAfter(text, "## Severity")
	lines := severityLines(section)
	ranks := standards.Severities()
	if len(lines) != len(ranks) {
		return append(problems, fmt.Sprintf("the severity section has %d entries and the Go list has %d", len(lines), len(ranks)))
	}
	for i, rank := range ranks {
		label, value, ok := strings.Cut(lines[i], ": ")
		if !ok || label != string(rank) {
			problems = append(problems, "the severity section entry "+string(rank)+" is out of order")
			continue
		}
		count := len(strings.Fields(value))
		if count < 8 || count > 25 {
			problems = append(problems, fmt.Sprintf("the %s definition has %d words", rank, count))
		}
		if !strings.HasSuffix(value, ".") {
			problems = append(problems, "the "+string(rank)+" definition does not end with a period")
		}
	}
	return problems
}

func sectionAfter(text, heading string) string {
	_, rest, ok := strings.Cut(text, heading)
	if !ok {
		return ""
	}
	rest = strings.TrimPrefix(rest, "\n")
	if i := strings.Index(rest, "\n## "); i >= 0 {
		return rest[:i]
	}
	return rest
}

func severityLines(section string) []string {
	var lines []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "- ") {
			break
		}
		lines = append(lines, strings.TrimPrefix(line, "- "))
	}
	return lines
}

func proseProblems(name, text string) []string {
	var problems []string
	if kind, ok := dashKind(text); ok {
		problems = append(problems, name+" has an "+kind)
	}
	if bannedWords.MatchString(text) {
		problems = append(problems, name+" has a banned compliance word")
	}
	return problems
}

func dashKind(text string) (string, bool) {
	if strings.ContainsRune(text, '\u2014') {
		return "em dash", true
	}
	if strings.ContainsRune(text, '\u2013') {
		return "en dash", true
	}
	return "", false
}

func parseArea(area standards.Area, text string) ([]docRule, []string) {
	code, ok := area.Code()
	if !ok {
		return nil, []string{"area " + string(area) + " has no code"}
	}
	var problems []string
	var rules []docRule
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "## ") {
			continue
		}
		id := strings.TrimPrefix(line, "## ")
		var body []string
		j := i + 1
		for ; j < len(lines); j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "## ") {
				break
			}
			body = append(body, lines[j])
		}
		rule, ruleProblems := parseRule(string(area), code, id, body)
		problems = append(problems, ruleProblems...)
		if rule.id != "" {
			rules = append(rules, rule)
		}
		i = j - 1
	}
	if len(rules) == 0 {
		problems = append(problems, "the "+string(area)+" file has no rule")
	}
	if area == standards.AreaGCP {
		// A removed rule leaves a gap, so that the other rules keep their IDs.
		for i := 1; i < len(rules); i++ {
			if rules[i].id <= rules[i-1].id {
				problems = append(problems, rules[i].id+" is not in order")
			}
		}
		return rules, problems
	}
	for i, rule := range rules {
		want := fmt.Sprintf("SWL-%s-%03d", code, i+1)
		if rule.id != want {
			problems = append(problems, "the next ID is "+want+" and the file has "+rule.id)
		}
	}
	return rules, problems
}

func parseRule(area, code, heading string, lines []string) (docRule, []string) {
	var problems []string
	rule := docRule{area: area}
	if !regexp.MustCompile(`^SWL-` + code + `-[0-9]{3}$`).MatchString(heading) {
		problems = append(problems, "the heading "+heading+" does not match area "+area)
	}
	rule.id = heading
	want := []string{"ID", "Severity", "Statement", "Reason", "Source"}
	google := area == string(standards.AreaGCP)
	if google {
		want = append(want, "Fix")
	}
	index := 0
	inCheck := false
	var current *docRes
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if line == "### Check" {
			if inCheck {
				problems = append(problems, heading+" repeats the check section")
			}
			if index < len(want) {
				problems = append(problems, heading+" has a check section before the fields")
			}
			inCheck = true
			continue
		}
		label, value, ok := bullet(line)
		if !ok {
			problems = append(problems, heading+" has a line that is not a field: "+line)
			continue
		}
		if !inCheck {
			if index < len(want) && label == want[index] {
				assignHeader(&rule, label, value)
				index++
				continue
			}
			if index == len(want) && label == "Benchmark" {
				if !benchPattern.MatchString(value) {
					problems = append(problems, heading+" has a benchmark line that is not a control number and a link")
				}
				index++
				continue
			}
			problems = append(problems, heading+" has the field "+label+" out of order")
			continue
		}
		switch label {
		case "Resource type":
			if current != nil {
				problems = append(problems, finishResource(heading, current)...)
			}
			if _, known := discoverFiles[value]; !known {
				problems = append(problems, heading+" has an unknown resource type "+value)
			}
			rule.resources = append(rule.resources, docRes{typ: value})
			current = &rule.resources[len(rule.resources)-1]
		case "Attribute keys":
			if current == nil {
				problems = append(problems, heading+" names an attribute key before a resource type")
				continue
			}
			if !keyPattern.MatchString(value) {
				problems = append(problems, heading+" has an attribute key that is not a stored key shape: "+value)
				continue
			}
			current.attrs = append(current.attrs, value)
		case "Resource field":
			if current == nil {
				problems = append(problems, heading+" names a resource field before a resource type")
				continue
			}
			if _, known := resourceFields[value]; !known {
				problems = append(problems, heading+" has a resource field that is not readable: "+value)
				continue
			}
			current.fields = append(current.fields, value)
		case "Link relation":
			if current == nil {
				problems = append(problems, heading+" names a link before a resource type")
				continue
			}
			if _, known := linkRelations[value]; !known {
				problems = append(problems, heading+" has a relation that discovery does not store: "+value)
			}
			current.links = append(current.links, docLink{relation: value})
		case "Link target type":
			if current == nil || len(current.links) == 0 || current.links[len(current.links)-1].target != "" {
				problems = append(problems, heading+" has a target type with no relation")
				continue
			}
			if _, known := discoverFiles[value]; !known {
				problems = append(problems, heading+" has an unknown link target type "+value)
			}
			current.links[len(current.links)-1].target = value
		case "Pass", "Fail", "Skip", "Note", "Not read":
			problems = append(problems, fieldProblems(heading, label, value)...)
		default:
			problems = append(problems, heading+" has an unknown check field "+label)
		}
	}
	if !inCheck {
		problems = append(problems, heading+" has no check section")
	}
	if index < len(want) {
		problems = append(problems, heading+" has no "+want[index]+" field")
	}
	if current != nil {
		problems = append(problems, finishResource(heading, current)...)
	}
	if rule.id != heading {
		problems = append(problems, heading+" ID field does not match the heading")
	}
	if rule.severity != "" && !knownSeverityValue(rule.severity) {
		problems = append(problems, heading+" has a severity that is not defined")
	}
	problems = append(problems, fieldProblems(heading, "Statement", rule.statement)...)
	problems = append(problems, fieldProblems(heading, "Reason", rule.reason)...)
	problems = append(problems, fieldProblems(heading, "Fix", rule.fix)...)
	if !strings.HasPrefix(rule.source, "https://") || strings.Contains(rule.source, " ") {
		problems = append(problems, heading+" source is not one https link")
	}
	if !hasLabel(lines, "Pass") {
		problems = append(problems, heading+" has no Pass line")
	}
	if !hasLabel(lines, "Fail") {
		problems = append(problems, heading+" has no Fail line")
	}
	if google && !hasLabel(lines, "Not read") {
		problems = append(problems, heading+" has no Not read line")
	}
	attrs := 0
	for _, res := range rule.resources {
		attrs += len(res.attrs)
	}
	if attrs == 0 {
		problems = append(problems, heading+" names no attribute key")
	}
	return rule, problems
}

func assignHeader(rule *docRule, label, value string) {
	switch label {
	case "ID":
		rule.id = value
	case "Severity":
		rule.severity = value
	case "Statement":
		rule.statement = value
	case "Reason":
		rule.reason = value
	case "Source":
		rule.source = value
	case "Fix":
		rule.fix = value
	}
}

func finishResource(heading string, res *docRes) []string {
	var problems []string
	if len(res.attrs) == 0 && len(res.fields) == 0 && len(res.links) == 0 {
		problems = append(problems, heading+" has a resource type with no keys")
	}
	for _, link := range res.links {
		if link.target == "" {
			problems = append(problems, heading+" has a relation with no target type")
		}
	}
	return problems
}

func fieldProblems(heading, label, value string) []string {
	if value == "" {
		return nil
	}
	var problems []string
	if kind, ok := dashKind(value); ok {
		problems = append(problems, heading+" "+label+" has an "+kind)
	}
	if bannedWords.MatchString(value) {
		problems = append(problems, heading+" "+label+" has a banned compliance word")
	}
	if !strings.HasSuffix(value, ".") {
		problems = append(problems, heading+" "+label+" does not end with a period")
	}
	count := len(strings.Fields(strings.ReplaceAll(value, "`", "")))
	if limit, ok := wordLimit[label]; ok && count > limit {
		problems = append(problems, fmt.Sprintf("%s %s has %d words and the limit is %d words", heading, label, count, limit))
	}
	return problems
}

func knownSeverity(value standards.Severity) bool {
	for _, rank := range standards.Severities() {
		if rank == value {
			return true
		}
	}
	return false
}

func bullet(line string) (string, string, bool) {
	if !strings.HasPrefix(line, "- ") {
		return "", "", false
	}
	label, value, ok := strings.Cut(strings.TrimPrefix(line, "- "), ": ")
	if !ok || label == "" || strings.TrimSpace(value) == "" {
		return "", "", false
	}
	return label, strings.TrimSpace(value), true
}

func hasLabel(lines []string, label string) bool {
	for _, raw := range lines {
		got, _, ok := bullet(strings.TrimSpace(raw))
		if ok && got == label {
			return true
		}
	}
	return false
}

func keyProblems(root string, rules []docRule) []string {
	var problems []string
	for _, rule := range rules {
		for _, res := range rule.resources {
			file := discoverFiles[res.typ]
			for _, key := range res.attrs {
				if !keySupported(root, file, key) {
					problems = append(problems, rule.id+" attribute "+key+" is not in "+file)
				}
			}
		}
	}
	return problems
}

func keySupported(root, file, pattern string) bool {
	text, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return false
	}
	source := string(text)
	if !strings.Contains(pattern, "N") {
		return strings.Contains(source, `"`+pattern+`"`)
	}
	for _, part := range strings.Split(pattern, "N") {
		part = strings.Trim(part, "_")
		if len(part) < 3 {
			continue
		}
		if !strings.Contains(source, part) {
			return false
		}
	}
	return true
}

func matchProblems(parsed []docRule, catalog []standards.Rule) []string {
	var problems []string
	if len(parsed) != len(catalog) {
		problems = append(problems, fmt.Sprintf("the Markdown has %d rules and the Go catalog has %d rules", len(parsed), len(catalog)))
	}
	n := len(parsed)
	if len(catalog) < n {
		n = len(catalog)
	}
	for i := 0; i < n; i++ {
		md := parsed[i]
		rule := catalog[i]
		if md.id != rule.ID {
			problems = append(problems, fmt.Sprintf("position %d has Markdown ID %s and Go ID %s", i+1, md.id, rule.ID))
			continue
		}
		if md.area != string(rule.Area) {
			problems = append(problems, md.id+" area is "+md.area+" in Markdown and "+string(rule.Area)+" in Go")
		}
		if md.severity != string(rule.Severity) {
			problems = append(problems, md.id+" severity is "+md.severity+" in Markdown and "+string(rule.Severity)+" in Go")
		}
		got, ok := standards.Lookup(md.id)
		if !ok || got != rule {
			problems = append(problems, md.id+" does not match Lookup")
		}
	}
	return problems
}

func knownSeverityValue(value string) bool {
	return knownSeverity(standards.Severity(value))
}

func sampleFile(code, number, severity string) string {
	return "# Sample\n\n" + sampleRule(code, number, severity)
}

func sampleRule(code, number, severity string) string {
	id := fmt.Sprintf("SWL-%s-%s", code, number)
	return strings.Join([]string{
		"## " + id,
		"",
		"- ID: " + id,
		"- Severity: " + severity,
		"- Statement: A bucket blocks all public access.",
		"- Reason: A public bucket can expose objects on the internet.",
		"- Source: https://example.com/standards",
		"",
		"### Check",
		"",
		"- Resource type: aws_s3_bucket",
		"- Attribute keys: versioning",
		"- Pass: The value is Enabled.",
		"- Fail: The key is absent.",
		"",
	}, "\n")
}

func containsProblem(problems []string, want string) bool {
	for _, problem := range problems {
		if strings.Contains(problem, want) {
			return true
		}
	}
	return false
}
