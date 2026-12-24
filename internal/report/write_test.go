package report

import (
	"github.com/itstoni0/swale/internal/inventory"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestReportFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := Write("", nil); err != nil {
		t.Fatal(err)
	}
	if err := Write(filepath.Join(DefaultDir, "report.md"), nil); err == nil {
		t.Fatal("accepted file as directory")
	}
	if err := os.MkdirAll("bad/report.md", 0700); err != nil {
		t.Fatal(err)
	}
	if err := Write("bad", nil); err == nil {
		t.Fatal("replaced directory")
	}
}
func TestReportGolden(t *testing.T) {
	inv := inventory.Inventory{Resources: []inventory.Resource{{Type: "aws_db_instance", ID: "b", Attributes: map[string]string{"secret": "private-value"}}, {Type: "aws_db_instance", ID: "a"}}}
	for i := 0; i < 2; i++ {
		dir := t.TempDir()
		if err := Write(dir, Grade(inv, nil, time.Time{})); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"report.json", "report.md"} {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Fatalf("%s changed", name)
			}
		}
		slices.Reverse(inv.Resources)
	}
}
func TestIncompleteEvidence(t *testing.T) {
	resources := []inventory.Resource{
		{Type: "aws_vpc", ID: "v"},
		{Type: "aws_nat_gateway", Links: []inventory.Link{{Relation: "member_of", TargetType: "aws_vpc", TargetID: "v"}}},
		{Type: "aws_ecs_service", Attributes: map[string]string{"task_definition": "task", "target_group_1": "missing"}},
		{Type: "aws_ecs_task_definition", ID: "task", Attributes: map[string]string{"compatibility_1": "FARGATE"}},
		{Type: "aws_s3_bucket", Attributes: map[string]string{"encryption_rule_count": "1", "encryption_1_algorithm": "invalid"}},
		{Type: "aws_iam_role", Attributes: map[string]string{"out_of_scope": "true"}},
		{Type: "aws_iam_role", Attributes: map[string]string{"trust_policy": "{}"}},
		{Type: "aws_iam_role", Attributes: map[string]string{"trust_policy": `{"Statement":{"Effect":"Allow"}}`}},
	}
	findings := Grade(inventory.Inventory{Resources: resources}, nil, time.Time{})
	for _, rule := range []string{"SWL-NET-004", "SWL-ALB-003", "SWL-S3-002", "SWL-IAM-005"} {
		if !slices.ContainsFunc(findings, func(f Finding) bool { return f.Rule == rule }) {
			t.Error(rule)
		}
	}
}
