// Package report checks inventory against the Swale architecture standards.
package report

import (
	"encoding/json"
	"fmt"
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/standards"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Finding is one rule that a resource breaks, or one rule that could not read its data.
// Result is empty when the resource breaks the rule.
// Result is not-read when the rule could not read its data, and the rule then does not pass.
type Finding struct {
	Rule     string             `json:"rule"`
	Severity standards.Severity `json:"severity"`
	Resource string             `json:"resource"`
	Reason   string             `json:"reason"`
	Result   string             `json:"result,omitempty"`
}

// Grade returns each finding for inv at the time now.
// read holds the resource types that the last scan of each Google Cloud project read.
// The AWS rules do not use read and now.
func Grade(inv inventory.Inventory, read map[string][]string, now time.Time) []Finding {
	out := []Finding{}
	for _, r := range inv.Resources {
		for _, rule := range standards.All() {
			if fails(rule.ID, r, inv.Resources) {
				out = append(out, Finding{Rule: rule.ID, Severity: rule.Severity, Resource: r.Type + "/" + r.ID, Reason: reasons[rule.ID]})
			}
		}
	}
	out = append(out, gradeGoogle(inv, read, now)...)
	ranks := standards.Severities()
	slices.SortFunc(out, func(a, b Finding) int {
		if n := slices.Index(ranks, a.Severity) - slices.Index(ranks, b.Severity); n != 0 {
			return n
		}
		if n := strings.Compare(a.Resource, b.Resource); n != 0 {
			return n
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	return out
}

var indexed = regexp.MustCompile(`^([a-z_]+)_([1-9][0-9]*)(_[a-z_]+)?$`)

func values(r inventory.Resource, prefix, suffix string) []string {
	var out []string
	for k, v := range r.Attributes {
		m := indexed.FindStringSubmatch(k)
		if m != nil && m[1] == prefix && m[3] == suffix {
			out = append(out, v)
		}
	}
	return out
}
func linked(r inventory.Resource, relation, typ string) []string {
	var ids []string
	for _, l := range r.Links {
		if l.TargetType == typ && l.Relation == relation {
			ids = append(ids, l.TargetID)
		}
	}
	return ids
}
func zonesFail(ids []string, all []inventory.Resource) bool {
	zones := map[string]bool{}
	for _, id := range ids {
		zone := ""
		for _, r := range all {
			if r.Type == "aws_subnet" && r.ID == id {
				zone = r.Attributes["availability_zone"]
				break
			}
		}
		if zone == "" {
			return true
		}
		zones[zone] = true
	}
	return len(zones) < 2
}

// blockFails reports whether a public access block is absent or has a key that is not true.
func blockFails(a map[string]string) bool {
	for _, k := range []string{"public_access_block", "block_public_acls", "ignore_public_acls", "block_public_policy", "restrict_public_buckets"} {
		if a[k] != "true" {
			return true
		}
	}
	return false
}
func below(v string, n int) bool { x, e := strconv.Atoi(v); return e != nil || x < n }
func fails(rule string, r inventory.Resource, all []inventory.Resource) bool {
	a := r.Attributes
	switch rule {
	case "SWL-NET-001":
		return r.Type == "aws_vpc" && a["is_default"] != "false"
	case "SWL-NET-002", "SWL-NET-004":
		if r.Type != "aws_vpc" {
			return false
		}
		var ids []string
		for _, child := range all {
			if !slices.Contains(linked(child, "member_of", "aws_vpc"), r.ID) {
				continue
			}
			if rule == "SWL-NET-002" && child.Type == "aws_subnet" {
				ids = append(ids, child.ID)
			}
			if rule == "SWL-NET-004" && child.Type == "aws_nat_gateway" {
				subnets := linked(child, "uses", "aws_subnet")
				if len(subnets) == 0 {
					return true
				}
				ids = append(ids, subnets...)
			}
		}
		return len(ids) > 0 && zonesFail(ids, all)
	case "SWL-NET-003":
		return r.Type == "aws_subnet" && a["map_public_ip_on_launch"] != "false"
	case "SWL-NET-005":
		if !slices.Contains([]string{"aws_lb", "aws_db_instance", "aws_ecs_service"}, r.Type) {
			return false
		}
		groups := values(r, "security_group", "")
		for _, g := range all {
			if g.Type == "aws_security_group" && g.Attributes["group_name"] == "default" && slices.Contains(groups, g.ID) {
				return true
			}
		}
	case "SWL-NET-006":
		return r.Type == "aws_security_group" && openIngress(a, databasePorts)
	case "SWL-NET-007":
		return r.Type == "aws_security_group" && openIngress(a, adminPorts)
	case "SWL-NET-008":
		return r.Type == "aws_security_group" && defaultGroupOpen(a)
	case "SWL-NET-009":
		return r.Type == "aws_subnet" && databaseSubnetPublic(r, all)
	case "SWL-NET-010":
		return r.Type == "aws_vpc" && (a["enable_dns_hostnames"] != "true" || a["enable_dns_support"] != "true")
	case "SWL-NET-011":
		return r.Type == "aws_vpc" && !activeFlowLog(a)
	case "SWL-S3-001":
		return r.Type == "aws_s3_bucket" && blockFails(a)
	case "SWL-S3-006":
		return r.Type == "aws_s3_account_public_access_block" && blockFails(a)
	case "SWL-S3-002":
		if r.Type != "aws_s3_bucket" {
			return false
		}
		n, e := strconv.Atoi(a["encryption_rule_count"])
		vs := values(r, "encryption", "_algorithm")
		if e != nil || n < 1 || len(vs) != n {
			return true
		}
		for i := 0; i < n; i++ {
			if !slices.Contains([]string{"AES256", "aws:kms", "aws:kms:dsse"}, a[fmt.Sprintf("encryption_%d_algorithm", i+1)]) {
				return true
			}
		}
	case "SWL-S3-003":
		return r.Type == "aws_s3_bucket" && a["versioning"] != "Enabled"
	case "SWL-S3-004", "SWL-S3-005":
		return r.Type == "aws_s3_bucket" && policyFails(rule, r)
	case "SWL-S3-007":
		return r.Type == "aws_s3_bucket" && a["versioning"] == "Enabled" && a["mfa_delete"] != "Enabled"
	case "SWL-IAM-001", "SWL-IAM-002", "SWL-IAM-003", "SWL-IAM-004", "SWL-IAM-005":
		return r.Type == "aws_iam_role" && policyFails(rule, r)
	case "SWL-ECS-001":
		return r.Type == "aws_ecs_service" && a["assign_public_ip"] != "" && a["assign_public_ip"] != "DISABLED"
	case "SWL-ECS-002":
		return r.Type == "aws_ecs_task_definition" && (a["task_role_arn"] == "" || a["task_role_arn"] == a["execution_role_arn"])
	case "SWL-ECS-003":
		if r.Type == "aws_ecs_task_definition" {
			for _, img := range values(r, "container", "_image") {
				_, tag, ok := strings.Cut(path.Base(img), ":")
				if !strings.Contains(img, "@") && (!ok || tag == "" || tag == "latest") {
					return true
				}
			}
		}
	case "SWL-ECS-006", "SWL-ECS-007":
		if r.Type != "aws_ecs_task_definition" {
			return false
		}
		n, e := strconv.Atoi(a["container_count"])
		if e != nil || n < 1 {
			return true
		}
		for i := 1; i <= n; i++ {
			if rule == "SWL-ECS-006" {
				if a[fmt.Sprintf("container_%d_privileged", i)] != "false" {
					return true
				}
			} else if a[fmt.Sprintf("container_%d_readonly_root_filesystem", i)] != "true" {
				return true
			}
		}
	case "SWL-ECS-004":
		return r.Type == "aws_ecs_service" && below(a["desired_count"], 2)
	case "SWL-ECS-005":
		ids := linked(r, "uses", "aws_subnet")
		return r.Type == "aws_ecs_service" && len(ids) > 0 && zonesFail(ids, all)
	case "SWL-ALB-001":
		if r.Type != "aws_lb" || a["scheme"] != "internet-facing" {
			return false
		}
		for _, l := range all {
			if l.Type == "aws_lb_listener" && l.Attributes["load_balancer"] == r.ID && l.Attributes["protocol"] == "HTTPS" && l.Attributes["port"] == "443" {
				return false
			}
		}
		return true
	case "SWL-ALB-002":
		if r.Type != "aws_lb_listener" || a["protocol"] != "HTTPS" {
			return false
		}
		for _, tok := range []string{"TLS13-1-3", "TLS13-1-2", "TLS-1-2-", "FS-1-2"} {
			if strings.Contains(a["ssl_policy"], tok) {
				return false
			}
		}
		return true
	case "SWL-ALB-003":
		if r.Type != "aws_ecs_service" {
			return false
		}
		fargate := a["launch_type"] == "FARGATE"
		targets := map[string]bool{}
		for _, x := range all {
			if x.Type == "aws_ecs_task_definition" && (a["task_definition"] != "" && (x.ARN == a["task_definition"] || x.ID == a["task_definition"])) && slices.Contains(values(x, "compatibility", ""), "FARGATE") {
				fargate = true
			}
			if x.Type == "aws_lb_target_group" && x.Attributes["target_type"] == "ip" {
				targets[x.ARN] = true
			}
		}
		if fargate {
			for _, arn := range values(r, "target_group", "") {
				if !targets[arn] {
					return true
				}
			}
		}
	case "SWL-ALB-004":
		return r.Type == "aws_lb_target_group" && (a["protocol"] == "HTTP" || a["protocol"] == "HTTPS") && !strings.HasPrefix(a["health_check_path"], "/")
	case "SWL-ALB-005":
		return r.Type == "aws_lb" && zonesFail(linked(r, "uses", "aws_subnet"), all)
	case "SWL-ALB-006":
		if r.Type != "aws_lb_listener" || a["protocol"] != "HTTP" {
			return false
		}
		for k, v := range a {
			m := indexed.FindStringSubmatch(k)
			if m != nil && m[1] == "default_action" && m[3] == "_type" && v == "redirect" && a["default_action_"+m[2]+"_redirect_protocol"] == "HTTPS" {
				return false
			}
		}
		return true
	case "SWL-ALB-007":
		return r.Type == "aws_lb" && (a["access_logs_enabled"] != "true" || a["access_logs_bucket"] == "")
	case "SWL-ALB-008":
		return r.Type == "aws_lb" && a["deletion_protection"] != "true"
	case "SWL-ALB-009":
		return r.Type == "aws_lb" && a["drop_invalid_header_fields"] != "true"
	case "SWL-RDS-001":
		return r.Type == "aws_db_instance" && a["storage_encrypted"] != "true"
	case "SWL-RDS-002":
		return r.Type == "aws_db_instance" && a["publicly_accessible"] != "false"
	case "SWL-RDS-003":
		return r.Type == "aws_db_instance" && below(a["backup_retention_period"], 7)
	case "SWL-RDS-004":
		return r.Type == "aws_db_instance" && a["deletion_protection"] != "true"
	case "SWL-RDS-005":
		return r.Type == "aws_db_instance" && a["multi_az"] != "true"
	case "SWL-RDS-006":
		return r.Type == "aws_db_instance" && a["auto_minor_version_upgrade"] != "true"
	case "SWL-RDS-007":
		if r.Type != "aws_db_instance" || (a["engine"] != "" && !slices.Contains([]string{"mariadb", "mysql", "postgres", "aurora-mysql", "aurora-postgresql"}, a["engine"])) {
			return false
		}
		return a["iam_database_authentication_enabled"] != "true"
	case "SWL-RDS-008":
		return r.Type == "aws_db_instance" && !strings.HasPrefix(a["engine"], "aurora") && a["read_replica_source"] == "" && a["read_replica_source_cluster"] == "" && !slices.Contains([]string{"active", "creating", "rotating"}, a["master_user_secret_status"])
	}
	return false
}

func stringsOf(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, i := range x {
			if s, ok := i.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
func policyFails(rule string, r inventory.Resource) bool {
	a := r.Attributes
	docs := []string{a["trust_policy"]}
	switch rule {
	case "SWL-S3-004", "SWL-S3-005":
		v, ok := a["bucket_policy"]
		if !ok {
			return rule == "SWL-S3-004"
		}
		docs = []string{v}
	case "SWL-IAM-002", "SWL-IAM-003":
		if a["out_of_scope"] == "true" {
			return false
		}
		if a["out_of_scope"] == "" {
			return true
		}
		if rule == "SWL-IAM-003" {
			for _, arn := range values(r, "attached_policy", "_arn") {
				if strings.Contains(arn, ":iam::aws:policy/AdministratorAccess") {
					return true
				}
			}
			return false
		}
		docs = append(values(r, "inline_policy", "_document"), values(r, "attached_policy", "_document")...)
	}
	for _, doc := range docs {
		var p struct{ Statement json.RawMessage }
		if json.Unmarshal([]byte(doc), &p) != nil {
			return true
		}
		var ss []map[string]any
		if json.Unmarshal(p.Statement, &ss) != nil {
			var s map[string]any
			if json.Unmarshal(p.Statement, &s) != nil || s == nil {
				return true
			}
			ss = []map[string]any{s}
		}
		for _, s := range ss {
			principal := s["Principal"]
			if m, ok := principal.(map[string]any); ok {
				principal = m["AWS"]
			}
			principals := stringsOf(principal)
			public := slices.Contains(principals, "*")
			actions := stringsOf(s["Action"])
			wild := slices.Contains(actions, "*")
			allS3 := wild || slices.Contains(actions, "s3:*")
			condition, _ := s["Condition"].(map[string]any)
			if rule == "SWL-S3-004" {
				b, _ := condition["Bool"].(map[string]any)
				if s["Effect"] == "Deny" && public && allS3 && fmt.Sprint(b["aws:SecureTransport"]) == "false" {
					return false
				}
			}
			if s["Effect"] != "Allow" {
				continue
			}
			switch rule {
			case "SWL-S3-005":
				if public && allS3 {
					return true
				}
			case "SWL-IAM-001":
				if public {
					return true
				}
			case "SWL-IAM-002":
				if wild && slices.Contains(stringsOf(s["Resource"]), "*") {
					return true
				}
			case "SWL-IAM-004":
				for _, arn := range principals {
					parts := strings.SplitN(arn, ":", 6)
					if len(parts) == 6 && parts[5] == "root" && parts[4] != r.Account && len(condition) == 0 {
						return true
					}
				}
			case "SWL-IAM-005":
				if len(actions) == 0 {
					return true
				}
				for _, action := range actions {
					if !slices.Contains([]string{"sts:AssumeRole", "sts:AssumeRoleWithSAML", "sts:AssumeRoleWithWebIdentity", "sts:TagSession", "sts:SetSourceIdentity"}, action) {
						return true
					}
				}
			}
		}
	}
	return rule == "SWL-S3-004"
}
