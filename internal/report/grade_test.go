package report

import (
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/standards"
	"slices"
	"testing"
	"time"
)

func TestRules(t *testing.T) {
	type attrs = map[string]string
	subnet := func(id, zone string) inventory.Resource {
		return inventory.Resource{Type: "aws_subnet", ID: id, Attributes: attrs{"availability_zone": zone}, Links: []inventory.Link{{Relation: "member_of", TargetType: "aws_vpc", TargetID: "v"}}}
	}
	use := func(id string) inventory.Link {
		return inventory.Link{Relation: "uses", TargetType: "aws_subnet", TargetID: id}
	}
	a, b := subnet("a", "z1"), subnet("b", "z2")
	nat := func(id string) inventory.Resource {
		return inventory.Resource{Type: "aws_nat_gateway", Links: []inventory.Link{use(id), a.Links[0]}}
	}
	dbGroup := inventory.Resource{Type: "aws_db_subnet_group", ID: "db", Links: []inventory.Link{use("v")}}
	table := func(at attrs, links ...inventory.Link) inventory.Resource {
		return inventory.Resource{Type: "aws_route_table", Attributes: at, Links: links}
	}
	allow := `{"Statement":{"Effect":"Allow","Principal":"*","Action":"*","Resource":"*"}}`
	trust := `{"Statement":{"Effect":"Allow","Principal":{"Service":"ecs.amazonaws.com"},"Action":"sts:AssumeRole"}}`
	deny := `{"Statement":{"Effect":"Deny","Principal":{"AWS":"*"},"Action":["s3:*"],"Condition":{"Bool":{"aws:SecureTransport":"false"}}}}`
	type example struct {
		rule, typ  string
		pass, fail attrs
		links      []inventory.Link
		good, bad  []inventory.Resource
	}
	tests := []example{
		{"SWL-NET-001", "aws_vpc", attrs{"is_default": "false"}, nil, nil, nil, nil},
		{"SWL-NET-002", "aws_vpc", nil, nil, nil, []inventory.Resource{a, b}, []inventory.Resource{a}},
		{"SWL-NET-003", "aws_subnet", attrs{"map_public_ip_on_launch": "false"}, nil, nil, nil, nil},
		{"SWL-NET-004", "aws_vpc", nil, nil, nil, []inventory.Resource{a, b, nat("a"), nat("b")}, []inventory.Resource{a, nat("a")}},
		{"SWL-NET-005", "aws_lb", nil, attrs{"security_group_1": "sg"}, nil, nil, []inventory.Resource{{Type: "aws_security_group", ID: "sg", Attributes: attrs{"group_name": "default"}}}},
		{"SWL-NET-006", "aws_security_group", attrs{"ingress_rule_count": "1", "ingress_1_protocol": "tcp", "ingress_1_from_port": "5432", "ingress_1_to_port": "5432", "ingress_1_source": "10.0.0.0/8"}, attrs{"ingress_rule_count": "1", "ingress_1_protocol": "tcp", "ingress_1_from_port": "5432", "ingress_1_to_port": "5432", "ingress_1_source": "0.0.0.0/0"}, nil, nil, nil},
		{"SWL-NET-007", "aws_security_group", attrs{"ingress_rule_count": "1", "ingress_1_protocol": "tcp", "ingress_1_from_port": "443", "ingress_1_to_port": "443", "ingress_1_source": "0.0.0.0/0"}, attrs{"ingress_rule_count": "1", "ingress_1_protocol": "tcp", "ingress_1_from_port": "22", "ingress_1_to_port": "22", "ingress_1_source": "::/0"}, nil, nil, nil},
		{"SWL-NET-008", "aws_security_group", attrs{"group_name": "default", "ingress_rule_count": "0", "egress_rule_count": "0"}, attrs{"group_name": "default", "ingress_rule_count": "0", "egress_rule_count": "1"}, nil, nil, nil},
		{"SWL-NET-009", "aws_subnet", nil, nil, nil, []inventory.Resource{dbGroup, table(attrs{"route_count": "1", "route_1_target": "local"}, use("v"))}, []inventory.Resource{dbGroup, table(attrs{"route_count": "1", "route_1_target": "igw-1"}, use("v"))}},
		{"SWL-NET-010", "aws_vpc", attrs{"enable_dns_hostnames": "true", "enable_dns_support": "true"}, attrs{"enable_dns_hostnames": "false", "enable_dns_support": "true"}, nil, nil, nil},
		{"SWL-NET-011", "aws_vpc", attrs{"flow_log_count": "1", "flow_log_1_status": "ACTIVE"}, attrs{"flow_log_count": "0"}, nil, nil, nil},
		{"SWL-S3-001", "aws_s3_bucket", attrs{"public_access_block": "true", "block_public_acls": "true", "ignore_public_acls": "true", "block_public_policy": "true", "restrict_public_buckets": "true"}, nil, nil, nil, nil},
		{"SWL-S3-002", "aws_s3_bucket", attrs{"encryption_rule_count": "1", "encryption_1_algorithm": "AES256"}, nil, nil, nil, nil},
		{"SWL-S3-003", "aws_s3_bucket", attrs{"versioning": "Enabled"}, nil, nil, nil, nil},
		{"SWL-S3-004", "aws_s3_bucket", attrs{"bucket_policy": deny}, attrs{"bucket_policy": allow}, nil, nil, nil},
		{"SWL-S3-005", "aws_s3_bucket", attrs{"bucket_policy": deny}, attrs{"bucket_policy": allow}, nil, nil, nil},
		{"SWL-S3-006", "aws_s3_account_public_access_block", attrs{"public_access_block": "true", "block_public_acls": "true", "ignore_public_acls": "true", "block_public_policy": "true", "restrict_public_buckets": "true"}, nil, nil, nil, nil},
		{"SWL-S3-007", "aws_s3_bucket", attrs{"versioning": "Enabled", "mfa_delete": "Enabled"}, attrs{"versioning": "Enabled"}, nil, nil, nil},
		{"SWL-IAM-001", "aws_iam_role", attrs{"trust_policy": trust}, attrs{"trust_policy": allow}, nil, nil, nil},
		{"SWL-IAM-002", "aws_iam_role", attrs{"out_of_scope": "false", "inline_policy_1_document": trust}, attrs{"out_of_scope": "false", "inline_policy_1_document": allow}, nil, nil, nil},
		{"SWL-IAM-003", "aws_iam_role", attrs{"out_of_scope": "false"}, attrs{"out_of_scope": "false", "attached_policy_1_arn": "arn:aws:iam::aws:policy/AdministratorAccess"}, nil, nil, nil},
		{"SWL-IAM-004", "aws_iam_role", attrs{"trust_policy": trust}, attrs{"trust_policy": `{"Statement":{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::other:root"}}}`}, nil, nil, nil},
		{"SWL-IAM-005", "aws_iam_role", attrs{"trust_policy": trust}, attrs{"trust_policy": allow}, nil, nil, nil},
		{"SWL-ECS-001", "aws_ecs_service", nil, attrs{"assign_public_ip": "ENABLED"}, nil, nil, nil},
		{"SWL-ECS-002", "aws_ecs_task_definition", attrs{"task_role_arn": "task"}, nil, nil, nil, nil},
		{"SWL-ECS-003", "aws_ecs_task_definition", attrs{"container_1_image": "app:v1"}, attrs{"container_1_image": "app:latest"}, nil, nil, nil},
		{"SWL-ECS-004", "aws_ecs_service", attrs{"desired_count": "2"}, nil, nil, nil, nil},
		{"SWL-ECS-005", "aws_ecs_service", nil, nil, []inventory.Link{use("a"), use("b")}, []inventory.Resource{a, b}, []inventory.Resource{a}},
		{"SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "1", "container_1_privileged": "false"}, attrs{"container_count": "1", "container_1_privileged": "true"}, nil, nil, nil},
		{"SWL-ECS-007", "aws_ecs_task_definition", attrs{"container_count": "1", "container_1_readonly_root_filesystem": "true"}, attrs{"container_count": "1"}, nil, nil, nil},
		{"SWL-ALB-001", "aws_lb", attrs{"scheme": "internet-facing"}, attrs{"scheme": "internet-facing"}, nil, []inventory.Resource{{Type: "aws_lb_listener", Attributes: attrs{"load_balancer": "v", "protocol": "HTTPS", "port": "443"}}}, nil},
		{"SWL-ALB-002", "aws_lb_listener", attrs{"protocol": "HTTPS", "ssl_policy": "policy-TLS13-1-2"}, attrs{"protocol": "HTTPS"}, nil, nil, nil},
		{"SWL-ALB-003", "aws_ecs_service", attrs{"launch_type": "FARGATE", "target_group_1": "tg"}, attrs{"launch_type": "FARGATE", "target_group_1": "tg"}, nil, []inventory.Resource{{Type: "aws_lb_target_group", ARN: "tg", Attributes: attrs{"target_type": "ip"}}}, nil},
		{"SWL-ALB-004", "aws_lb_target_group", attrs{"protocol": "HTTP", "health_check_path": "/"}, attrs{"protocol": "HTTP"}, nil, nil, nil},
		{"SWL-ALB-005", "aws_lb", nil, nil, []inventory.Link{use("a"), use("b")}, []inventory.Resource{a, b}, nil},
		{"SWL-ALB-006", "aws_lb_listener", attrs{"protocol": "HTTP", "default_action_1_type": "redirect", "default_action_1_redirect_protocol": "HTTPS"}, attrs{"protocol": "HTTP", "default_action_1_type": "forward"}, nil, nil, nil},
		{"SWL-ALB-007", "aws_lb", attrs{"access_logs_enabled": "true", "access_logs_bucket": "logs"}, attrs{"access_logs_enabled": "false", "access_logs_bucket": "logs"}, nil, nil, nil},
		{"SWL-ALB-008", "aws_lb", attrs{"deletion_protection": "true"}, attrs{"deletion_protection": "false"}, nil, nil, nil},
		{"SWL-ALB-009", "aws_lb", attrs{"drop_invalid_header_fields": "true"}, attrs{"drop_invalid_header_fields": "false"}, nil, nil, nil},
		{"SWL-RDS-001", "aws_db_instance", attrs{"storage_encrypted": "true"}, nil, nil, nil, nil},
		{"SWL-RDS-002", "aws_db_instance", attrs{"publicly_accessible": "false"}, nil, nil, nil, nil},
		{"SWL-RDS-003", "aws_db_instance", attrs{"backup_retention_period": "7"}, nil, nil, nil, nil},
		{"SWL-RDS-004", "aws_db_instance", attrs{"deletion_protection": "true"}, nil, nil, nil, nil},
		{"SWL-RDS-005", "aws_db_instance", attrs{"multi_az": "true"}, nil, nil, nil, nil},
		{"SWL-RDS-006", "aws_db_instance", attrs{"auto_minor_version_upgrade": "true"}, attrs{"auto_minor_version_upgrade": "false"}, nil, nil, nil},
		{"SWL-RDS-007", "aws_db_instance", attrs{"engine": "postgres", "iam_database_authentication_enabled": "true"}, attrs{"engine": "postgres", "iam_database_authentication_enabled": "false"}, nil, nil, nil},
		{"SWL-RDS-008", "aws_db_instance", attrs{"master_user_secret_status": "active"}, attrs{"master_user_secret_status": "impaired"}, nil, nil, nil},
	}
	// google_test.go tests the Google Cloud rules.
	aws := slices.DeleteFunc(standards.All(), func(r standards.Rule) bool { return r.Area == standards.AreaGCP })
	if len(tests) != len(aws) {
		t.Fatal("missing rule case")
	}
	for _, ex := range tests {
		t.Run(ex.rule, func(t *testing.T) {
			r := inventory.Resource{Type: ex.typ, ID: "v", Attributes: ex.pass, Links: ex.links}
			if fails(ex.rule, r, ex.good) {
				t.Error("pass fixture failed")
			}
			r.Attributes = ex.fail
			if !fails(ex.rule, r, ex.bad) {
				t.Error("fail fixture passed")
			}
		})
	}
}

func TestRuleEdgeCases(t *testing.T) {
	type attrs = map[string]string
	block := attrs{"public_access_block": "true", "block_public_acls": "true", "ignore_public_acls": "true", "block_public_policy": "true", "restrict_public_buckets": "true"}
	partial := attrs{"public_access_block": "true", "block_public_acls": "true", "ignore_public_acls": "true", "block_public_policy": "false", "restrict_public_buckets": "true"}
	tests := []struct {
		name, rule, typ string
		attrs           attrs
		fail            bool
	}{
		{"account block with one false key", "SWL-S3-006", "aws_s3_account_public_access_block", partial, true},
		{"account block absent", "SWL-S3-006", "aws_s3_account_public_access_block", nil, true},
		{"account rule skips a bucket", "SWL-S3-006", "aws_s3_bucket", nil, false},
		{"bucket rule skips the account block", "SWL-S3-001", "aws_s3_account_public_access_block", nil, false},
		{"bucket rule with a full block", "SWL-S3-001", "aws_s3_bucket", block, false},
		{"mfa delete disabled", "SWL-S3-007", "aws_s3_bucket", attrs{"versioning": "Enabled", "mfa_delete": "Disabled"}, true},
		{"mfa delete on a suspended bucket", "SWL-S3-007", "aws_s3_bucket", attrs{"versioning": "Suspended"}, false},
		{"mfa delete with no versioning", "SWL-S3-007", "aws_s3_bucket", nil, false},
		{"mfa delete rule skips a role", "SWL-S3-007", "aws_iam_role", attrs{"versioning": "Enabled"}, false},
		{"privileged key absent", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "1"}, true},
		{"privileged false in each container", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "2", "container_1_privileged": "false", "container_2_privileged": "false"}, false},
		{"privileged absent in the second container", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "2", "container_1_privileged": "false"}, true},
		{"privileged other text", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "1", "container_1_privileged": "yes"}, true},
		{"privileged in the second container", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "2", "container_1_privileged": "false", "container_2_privileged": "true"}, true},
		{"privileged with no container count", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_1_privileged": "false"}, true},
		{"privileged with a bad container count", "SWL-ECS-006", "aws_ecs_task_definition", attrs{"container_count": "0"}, true},
		{"privileged rule skips a service", "SWL-ECS-006", "aws_ecs_service", nil, false},
		{"read-only root false", "SWL-ECS-007", "aws_ecs_task_definition", attrs{"container_count": "1", "container_1_readonly_root_filesystem": "false"}, true},
		{"read-only root in each container", "SWL-ECS-007", "aws_ecs_task_definition", attrs{"container_count": "2", "container_1_readonly_root_filesystem": "true", "container_2_readonly_root_filesystem": "true"}, false},
		{"read-only root absent in the second container", "SWL-ECS-007", "aws_ecs_task_definition", attrs{"container_count": "2", "container_1_readonly_root_filesystem": "true"}, true},
		{"read-only root with no container count", "SWL-ECS-007", "aws_ecs_task_definition", attrs{"container_1_readonly_root_filesystem": "true"}, true},
		{"read-only root rule skips a service", "SWL-ECS-007", "aws_ecs_service", nil, false},
		{"https listener skips the redirect rule", "SWL-ALB-006", "aws_lb_listener", attrs{"protocol": "HTTPS"}, false},
		{"redirect to http fails", "SWL-ALB-006", "aws_lb_listener", attrs{"protocol": "HTTP", "default_action_1_type": "redirect", "default_action_1_redirect_protocol": "#{protocol}"}, true},
		{"redirect protocol on another action fails", "SWL-ALB-006", "aws_lb_listener", attrs{"protocol": "HTTP", "default_action_1_type": "forward", "default_action_2_type": "redirect", "default_action_1_redirect_protocol": "HTTPS"}, true},
		{"second action redirects to https", "SWL-ALB-006", "aws_lb_listener", attrs{"protocol": "HTTP", "default_action_1_type": "authenticate-oidc", "default_action_2_type": "redirect", "default_action_2_redirect_protocol": "HTTPS"}, false},
		{"listener without actions fails", "SWL-ALB-006", "aws_lb_listener", attrs{"protocol": "HTTP"}, true},
		{"access logs without bucket fail", "SWL-ALB-007", "aws_lb", attrs{"access_logs_enabled": "true"}, true},
		{"absent access logs fail", "SWL-ALB-007", "aws_lb", nil, true},
		{"absent deletion protection fails", "SWL-ALB-008", "aws_lb", nil, true},
		{"absent header drop fails", "SWL-ALB-009", "aws_lb", nil, true},
		{"absent minor upgrade fails", "SWL-RDS-006", "aws_db_instance", nil, true},
		{"sqlserver skips iam authentication", "SWL-RDS-007", "aws_db_instance", attrs{"engine": "sqlserver-ex"}, false},
		{"aurora checks iam authentication", "SWL-RDS-007", "aws_db_instance", attrs{"engine": "aurora-postgresql"}, true},
		{"absent engine checks iam authentication", "SWL-RDS-007", "aws_db_instance", nil, true},
		{"absent secret status fails", "SWL-RDS-008", "aws_db_instance", attrs{"engine": "postgres"}, true},
		{"rotating secret passes", "SWL-RDS-008", "aws_db_instance", attrs{"master_user_secret_status": "rotating"}, false},
		{"creating secret passes", "SWL-RDS-008", "aws_db_instance", attrs{"master_user_secret_status": "creating"}, false},
		{"read replica skips the secret rule", "SWL-RDS-008", "aws_db_instance", attrs{"engine": "postgres", "read_replica_source": "primary"}, false},
		{"cluster read replica skips the secret rule", "SWL-RDS-008", "aws_db_instance", attrs{"engine": "mysql", "read_replica_source_cluster": "aurora-primary"}, false},
		{"aurora skips the secret rule", "SWL-RDS-008", "aws_db_instance", attrs{"engine": "aurora-mysql"}, false},
		{"other type skips the database rules", "SWL-RDS-008", "aws_lb", nil, false},
		{"other type skips the load balancer rules", "SWL-ALB-008", "aws_db_instance", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := inventory.Resource{Type: tc.typ, ID: "v", Attributes: tc.attrs}
			if got := fails(tc.rule, r, nil); got != tc.fail {
				t.Fatalf("fails = %v, want %v", got, tc.fail)
			}
		})
	}
}

func TestMFADeleteFindingIsLowAndSortsLast(t *testing.T) {
	bucket := inventory.Resource{Type: "aws_s3_bucket", ID: "logs", Attributes: map[string]string{"versioning": "Enabled"}}
	got := Grade(inventory.Inventory{Resources: []inventory.Resource{bucket}}, nil, time.Time{})
	if len(got) < 2 {
		t.Fatalf("findings = %+v", got)
	}
	last := got[len(got)-1]
	if last.Rule != "SWL-S3-007" || last.Severity != standards.Low {
		t.Fatalf("last finding = %+v", last)
	}
	if got[0].Severity != standards.Critical {
		t.Fatalf("first finding = %+v", got[0])
	}
}
