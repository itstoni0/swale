# ALB

An ALB is an application load balancer.
HTTPS is the secure form of HTTP.
TLS is Transport Layer Security.
These rules grade load balancers, listeners, and target groups.
Each check uses attributes that load balancer discovery stores.

## SWL-ALB-001

- ID: SWL-ALB-001
- Severity: high
- Statement: An internet-facing load balancer has an HTTPS listener on port 443.
- Reason: HTTPS protects the web traffic in transit.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/create-https-listener.html

### Check

- Resource type: aws_lb
- Attribute keys: scheme
- Resource type: aws_lb_listener
- Attribute keys: protocol
- Attribute keys: port
- Attribute keys: load_balancer
- Skip: The check does not apply when scheme is not internet-facing.
- Pass: One listener has load_balancer equal to the load balancer id.
- Pass: That listener has protocol HTTPS and port 443.
- Fail: No listener meets every pass line.
- Note: The port value is the decimal text 443.

## SWL-ALB-002

- ID: SWL-ALB-002
- Severity: high
- Statement: An HTTPS listener uses TLS 1.2 or TLS 1.3 only.
- Reason: TLS 1.0 and TLS 1.1 are weak protocols.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/describe-ssl-policies.html

### Check

- Resource type: aws_lb_listener
- Attribute keys: protocol
- Attribute keys: ssl_policy
- Skip: The check does not apply when protocol is not HTTPS.
- Pass: ssl_policy contains TLS13-1-3, TLS13-1-2, TLS-1-2-, or FS-1-2.
- Fail: ssl_policy is absent.
- Fail: ssl_policy has none of those tokens.
- Note: Those tokens are the AWS policy names for TLS 1.2 and TLS 1.3.

## SWL-ALB-003

- ID: SWL-ALB-003
- Severity: high
- Statement: A Fargate service sends traffic to a target group of type ip.
- Reason: The awsvpc network mode registers each task by IP address.
- Source: https://docs.aws.amazon.com/AmazonECS/latest/developerguide/service-load-balancing.html

### Check

- Resource type: aws_ecs_service
- Attribute keys: launch_type
- Attribute keys: task_definition
- Attribute keys: target_group_N
- Resource type: aws_ecs_task_definition
- Resource field: arn
- Attribute keys: compatibility_N
- Resource type: aws_lb_target_group
- Resource field: arn
- Attribute keys: target_type
- Skip: The check does not apply when launch_type is not FARGATE and no compatibility value is FARGATE.
- Skip: The check does not apply when the service has no target group.
- Pass: Each target_group_N value equals a target group ARN.
- Pass: That target group has target_type ip.
- Fail: The target group is absent from the inventory.
- Fail: The target_type value is not ip.
- Note: Fargate is the serverless ECS launch type.
- Note: awsvpc is the ECS network mode for one task.
- Note: IP is Internet Protocol.

## SWL-ALB-004

- ID: SWL-ALB-004
- Severity: medium
- Statement: An HTTP target group has a health check path.
- Reason: The path is the HTTP route that the health check calls.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/target-group-health-checks.html

### Check

- Resource type: aws_lb_target_group
- Attribute keys: protocol
- Attribute keys: health_check_path
- Skip: The check does not apply when protocol is not HTTP and is not HTTPS.
- Pass: The health_check_path value starts with a slash.
- Fail: The path is absent.
- Fail: The path does not start with a slash.

## SWL-ALB-005

- ID: SWL-ALB-005
- Severity: medium
- Statement: A load balancer uses subnets in at least two Availability Zones.
- Reason: One Availability Zone is a single place of failure.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/application-load-balancers.html

### Check

- Resource type: aws_lb
- Link relation: uses
- Link target type: aws_subnet
- Resource type: aws_subnet
- Attribute keys: availability_zone
- Pass: The linked subnets use two or more Availability Zones.
- Fail: The linked subnets use one Availability Zone.
- Fail: The load balancer has no subnet link.
- Fail: A linked subnet has an empty availability_zone value.

## SWL-ALB-006

- ID: SWL-ALB-006
- Severity: medium
- Statement: An HTTP listener redirects each request to HTTPS.
- Reason: A redirect stops web traffic in plain text.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/rule-action-types.html

### Check

- Resource type: aws_lb_listener
- Attribute keys: protocol
- Attribute keys: default_action_N_type
- Attribute keys: default_action_N_redirect_protocol
- Skip: The check does not apply when protocol is not HTTP.
- Pass: One default_action_N_type value is redirect.
- Pass: The default_action_N_redirect_protocol value for that action is HTTPS.
- Fail: No default action meets every pass line.
- Fail: The listener has no default action keys.

## SWL-ALB-007

- ID: SWL-ALB-007
- Severity: medium
- Statement: A load balancer writes access logs to an S3 bucket.
- Reason: Access logs record each request for audit and incident review.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/enable-access-logging.html

### Check

- Resource type: aws_lb
- Attribute keys: access_logs_enabled
- Attribute keys: access_logs_bucket
- Pass: The access_logs_enabled value is true.
- Pass: The access_logs_bucket value is not empty.
- Fail: The access_logs_enabled value is false.
- Fail: A key is absent.

## SWL-ALB-008

- ID: SWL-ALB-008
- Severity: medium
- Statement: Deletion protection is on for a load balancer.
- Reason: The guard blocks an accidental deletion of the load balancer.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/edit-load-balancer-attributes.html

### Check

- Resource type: aws_lb
- Attribute keys: deletion_protection
- Pass: The value is true.
- Fail: The value is false.
- Fail: The key is absent.

## SWL-ALB-009

- ID: SWL-ALB-009
- Severity: medium
- Statement: A load balancer drops HTTP header fields that are not valid.
- Reason: Header fields that are not valid can carry a request smuggling attack.
- Source: https://docs.aws.amazon.com/elasticloadbalancing/latest/application/edit-load-balancer-attributes.html

### Check

- Resource type: aws_lb
- Attribute keys: drop_invalid_header_fields
- Pass: The value is true.
- Fail: The value is false.
- Fail: The key is absent.
