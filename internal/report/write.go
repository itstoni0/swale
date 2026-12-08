package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultDir = ".swale"

func Write(dir string, findings []Finding) error {
	if dir == "" {
		dir = DefaultDir
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if findings == nil {
		findings = []Finding{}
	}
	// Finding has only string fields.
	data, _ := json.MarshalIndent(findings, "", "  ")
	var md strings.Builder
	md.WriteString("# Swale recommendations\n\n")
	if len(findings) == 0 {
		md.WriteString("No findings.\n")
	}
	for _, f := range findings {
		fmt.Fprintf(&md, "- %s (%s) %q. %s\n", f.Rule, f.Severity, strings.ReplaceAll(f.Resource, "\u2014", "-"), f.Reason)
	}
	for _, file := range []struct{ name, body string }{{"report.json", string(data) + "\n"}, {"report.md", md.String()}} {
		if err := os.WriteFile(filepath.Join(dir, file.name), []byte(file.body), 0600); err != nil {
			return err
		}
	}
	return nil
}
