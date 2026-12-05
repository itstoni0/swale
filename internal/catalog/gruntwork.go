package catalog

// gruntworkReason explains a Gruntwork entry.
// The public docs name the module source and the version.
// The module source is private, so this entry has no resource address.
const gruntworkReason = "The Gruntwork Library source is private. This entry stores the module source and the version. It does not store a resource address."

// Gruntwork returns the optional Gruntwork Library catalog.
// The result is a copy.
// Each source and each version come from the public Gruntwork docs.
// This catalog does not store a resource address.
// Callers do not download the module source.
func Gruntwork() Mapping {
	return clone(gruntworkMapping)
}

// gruntworkMapping references Gruntwork Library modules.
// It does not copy module source code.
var gruntworkMapping = Mapping{
	Name: NameGruntwork,
	Entries: map[string]Entry{
		// Public docs: VPC-App, version 0.30.0.
		"aws_vpc": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-vpc.git//modules/vpc-app",
			Version: "v0.30.0",
			Reason:  gruntworkReason,
		},
		// Public docs: Private S3 Bucket, version 1.9.0.
		"aws_s3_bucket": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-security.git//modules/private-s3-bucket",
			Version: "v1.9.0",
			Reason:  gruntworkReason,
		},
		// Public docs: Custom IAM Entity, version 1.9.0.
		// The module creates an IAM role, an IAM group, or both.
		"aws_iam_role": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-security.git//modules/custom-iam-entity",
			Version: "v1.9.0",
			Reason:  gruntworkReason,
		},
		// Public docs: ECS Cluster, version 1.4.2.
		"aws_ecs_cluster": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-ecs.git//modules/ecs-cluster",
			Version: "v1.4.2",
			Reason:  gruntworkReason,
		},
		// Public docs: ECS Service, version 1.4.2.
		"aws_ecs_service": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-ecs.git//modules/ecs-service",
			Version: "v1.4.2",
			Reason:  gruntworkReason,
		},
		// Public docs: ECS Task Definition, version 1.4.2.
		"aws_ecs_task_definition": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-ecs.git//modules/ecs-task-definition",
			Version: "v1.4.2",
			Reason:  gruntworkReason,
		},
		// Public docs: Application Load Balancer, version 1.3.2.
		"aws_lb": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-load-balancer.git//modules/alb",
			Version: "v1.3.2",
			Reason:  gruntworkReason,
		},
		// Public docs: RDS, version 1.5.0.
		"aws_db_instance": {
			Source:  "git::git@github.com:gruntwork-io/terraform-aws-data-storage.git//modules/rds",
			Version: "v1.5.0",
			Reason:  gruntworkReason,
		},
	},
}
