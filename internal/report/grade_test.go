package report

import (
	"github.com/itstoni0/swale/internal/inventory"
	"github.com/itstoni0/swale/internal/standards"
	"testing"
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
		{"SWL-S3-001", "aws_s3_bucket", attrs{"public_access_block": "true", "block_public_acls": "true", "ignore_public_acls": "true", "block_public_policy": "true", "restrict_public_buckets": "true"}, nil, nil, nil, nil},
		{"SWL-S3-002", "aws_s3_bucket", attrs{"encryption_rule_count": "1", "encryption_1_algorithm": "AES256"}, nil, nil, nil, nil},
		{"SWL-S3-003", "aws_s3_bucket", attrs{"versioning": "Enabled"}, nil, nil, nil, nil},
		{"SWL-S3-004", "aws_s3_bucket", attrs{"bucket_policy": deny}, attrs{"bucket_policy": allow}, nil, nil, nil},
		{"SWL-S3-005", "aws_s3_bucket", attrs{"bucket_policy": deny}, attrs{"bucket_policy": allow}, nil, nil, nil},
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
		{"SWL-ALB-001", "aws_lb", attrs{"scheme": "internet-facing"}, attrs{"scheme": "internet-facing"}, nil, []inventory.Resource{{Type: "aws_lb_listener", Attributes: attrs{"load_balancer": "v", "protocol": "HTTPS", "port": "443"}}}, nil},
		{"SWL-ALB-002", "aws_lb_listener", attrs{"protocol": "HTTPS", "ssl_policy": "policy-TLS13-1-2"}, attrs{"protocol": "HTTPS"}, nil, nil, nil},
		{"SWL-ALB-003", "aws_ecs_service", attrs{"launch_type": "FARGATE", "target_group_1": "tg"}, attrs{"launch_type": "FARGATE", "target_group_1": "tg"}, nil, []inventory.Resource{{Type: "aws_lb_target_group", ARN: "tg", Attributes: attrs{"target_type": "ip"}}}, nil},
		{"SWL-ALB-004", "aws_lb_target_group", attrs{"protocol": "HTTP", "health_check_path": "/"}, attrs{"protocol": "HTTP"}, nil, nil, nil},
		{"SWL-ALB-005", "aws_lb", nil, nil, []inventory.Link{use("a"), use("b")}, []inventory.Resource{a, b}, nil},
		{"SWL-RDS-001", "aws_db_instance", attrs{"storage_encrypted": "true"}, nil, nil, nil, nil},
		{"SWL-RDS-002", "aws_db_instance", attrs{"publicly_accessible": "false"}, nil, nil, nil, nil},
		{"SWL-RDS-003", "aws_db_instance", attrs{"backup_retention_period": "7"}, nil, nil, nil, nil},
		{"SWL-RDS-004", "aws_db_instance", attrs{"deletion_protection": "true"}, nil, nil, nil, nil},
		{"SWL-RDS-005", "aws_db_instance", attrs{"multi_az": "true"}, nil, nil, nil, nil},
	}
	if len(tests) != len(standards.All()) {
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
