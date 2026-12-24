// Package standards lists the architecture rule IDs.
// The rule text is in the standards directory.
// Each rule has an ID, an area, and a severity.
// This package does not grade a resource.
package standards

// Severity is the rank of a rule.
type Severity string

// These are the severity values.
// The standards README defines each value.
const (
	// Critical is the highest severity.
	Critical Severity = "critical"
	// High is the second severity.
	High Severity = "high"
	// Medium is the third severity.
	Medium Severity = "medium"
	// Low is the lowest severity.
	Low Severity = "low"
)

// Area is the standards file that holds a rule.
type Area string

// These are the rule areas.
const (
	AreaNetwork Area = "network"
	AreaS3      Area = "s3"
	AreaIAM     Area = "iam"
	AreaECS     Area = "ecs"
	AreaALB     Area = "alb"
	AreaRDS     Area = "rds"
	AreaGCP     Area = "gcp"
)

// Rule is one architecture standard.
// The ID, the area, and the severity match the Markdown rule.
type Rule struct {
	ID       string
	Area     Area
	Severity Severity
}

// rules is the catalog in standards file order.
var rules = []Rule{
	{ID: "SWL-NET-001", Area: AreaNetwork, Severity: High},
	{ID: "SWL-NET-002", Area: AreaNetwork, Severity: High},
	{ID: "SWL-NET-003", Area: AreaNetwork, Severity: Medium},
	{ID: "SWL-NET-004", Area: AreaNetwork, Severity: Medium},
	{ID: "SWL-NET-005", Area: AreaNetwork, Severity: High},
	{ID: "SWL-NET-006", Area: AreaNetwork, Severity: Critical},
	{ID: "SWL-NET-007", Area: AreaNetwork, Severity: High},
	{ID: "SWL-NET-008", Area: AreaNetwork, Severity: High},
	{ID: "SWL-NET-009", Area: AreaNetwork, Severity: Medium},
	{ID: "SWL-NET-010", Area: AreaNetwork, Severity: Low},
	{ID: "SWL-NET-011", Area: AreaNetwork, Severity: Medium},
	{ID: "SWL-S3-001", Area: AreaS3, Severity: Critical},
	{ID: "SWL-S3-002", Area: AreaS3, Severity: High},
	{ID: "SWL-S3-003", Area: AreaS3, Severity: High},
	{ID: "SWL-S3-004", Area: AreaS3, Severity: High},
	{ID: "SWL-S3-005", Area: AreaS3, Severity: High},
	{ID: "SWL-S3-006", Area: AreaS3, Severity: High},
	{ID: "SWL-S3-007", Area: AreaS3, Severity: Low},
	{ID: "SWL-IAM-001", Area: AreaIAM, Severity: Critical},
	{ID: "SWL-IAM-002", Area: AreaIAM, Severity: Critical},
	{ID: "SWL-IAM-003", Area: AreaIAM, Severity: Critical},
	{ID: "SWL-IAM-004", Area: AreaIAM, Severity: High},
	{ID: "SWL-IAM-005", Area: AreaIAM, Severity: Medium},
	{ID: "SWL-ECS-001", Area: AreaECS, Severity: High},
	{ID: "SWL-ECS-002", Area: AreaECS, Severity: High},
	{ID: "SWL-ECS-003", Area: AreaECS, Severity: Medium},
	{ID: "SWL-ECS-004", Area: AreaECS, Severity: Medium},
	{ID: "SWL-ECS-005", Area: AreaECS, Severity: Medium},
	{ID: "SWL-ECS-006", Area: AreaECS, Severity: High},
	{ID: "SWL-ECS-007", Area: AreaECS, Severity: Medium},
	{ID: "SWL-ALB-001", Area: AreaALB, Severity: High},
	{ID: "SWL-ALB-002", Area: AreaALB, Severity: High},
	{ID: "SWL-ALB-003", Area: AreaALB, Severity: High},
	{ID: "SWL-ALB-004", Area: AreaALB, Severity: Medium},
	{ID: "SWL-ALB-005", Area: AreaALB, Severity: Medium},
	{ID: "SWL-ALB-006", Area: AreaALB, Severity: Medium},
	{ID: "SWL-ALB-007", Area: AreaALB, Severity: Medium},
	{ID: "SWL-ALB-008", Area: AreaALB, Severity: Medium},
	{ID: "SWL-ALB-009", Area: AreaALB, Severity: Medium},
	{ID: "SWL-RDS-001", Area: AreaRDS, Severity: Critical},
	{ID: "SWL-RDS-002", Area: AreaRDS, Severity: Critical},
	{ID: "SWL-RDS-003", Area: AreaRDS, Severity: High},
	{ID: "SWL-RDS-004", Area: AreaRDS, Severity: High},
	{ID: "SWL-RDS-005", Area: AreaRDS, Severity: Medium},
	{ID: "SWL-RDS-006", Area: AreaRDS, Severity: Medium},
	{ID: "SWL-RDS-007", Area: AreaRDS, Severity: Low},
	{ID: "SWL-RDS-008", Area: AreaRDS, Severity: High},
	{ID: "SWL-GCP-001", Area: AreaGCP, Severity: High},
	{ID: "SWL-GCP-002", Area: AreaGCP, Severity: Medium},
	{ID: "SWL-GCP-003", Area: AreaGCP, Severity: High},
	{ID: "SWL-GCP-004", Area: AreaGCP, Severity: High},
}

// All returns a copy of the rule catalog.
// The order is the order in the standards files.
func All() []Rule {
	out := make([]Rule, len(rules))
	copy(out, rules)
	return out
}

// Lookup returns the rule with the given ID.
// The bool is false when the ID is absent.
func Lookup(id string) (Rule, bool) {
	for _, rule := range rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return Rule{}, false
}

// Areas returns the area names in catalog order.
func Areas() []Area {
	return []Area{AreaNetwork, AreaS3, AreaIAM, AreaECS, AreaALB, AreaRDS, AreaGCP}
}

// Severities returns the severity values from highest to lowest.
func Severities() []Severity {
	return []Severity{Critical, High, Medium, Low}
}

// Code returns the area token in the rule ID.
// The bool is false when the area is unknown.
func (a Area) Code() (string, bool) {
	switch a {
	case AreaNetwork:
		return "NET", true
	case AreaS3:
		return "S3", true
	case AreaIAM:
		return "IAM", true
	case AreaECS:
		return "ECS", true
	case AreaALB:
		return "ALB", true
	case AreaRDS:
		return "RDS", true
	case AreaGCP:
		return "GCP", true
	default:
		return "", false
	}
}
