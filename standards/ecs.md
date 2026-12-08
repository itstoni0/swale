# ECS

ECS is Amazon Elastic Container Service.
These rules grade ECS services and task definitions.
Each check uses attributes that ECS discovery stores.

## SWL-ECS-001

- ID: SWL-ECS-001
- Severity: high
- Statement: A service does not assign a public IP address.
- Reason: A public address exposes the task to the internet.
- Source: https://docs.aws.amazon.com/AmazonECS/latest/developerguide/task-networking.html

### Check

- Resource type: aws_ecs_service
- Attribute keys: assign_public_ip
- Pass: The value is DISABLED, or the key is absent.
- Fail: The value is ENABLED.
- Fail: The value is any other text.

## SWL-ECS-002

- ID: SWL-ECS-002
- Severity: high
- Statement: A task definition has its own task role.
- Reason: The task role serves the application. The execution role serves the agent.
- Source: https://docs.aws.amazon.com/AmazonECS/latest/developerguide/task-iam-roles.html

### Check

- Resource type: aws_ecs_task_definition
- Attribute keys: task_role_arn
- Attribute keys: execution_role_arn
- Pass: task_role_arn has a value, and that value is not execution_role_arn.
- Fail: task_role_arn is absent.
- Fail: The two role ARN values are equal.

## SWL-ECS-003

- ID: SWL-ECS-003
- Severity: medium
- Statement: A container image does not use the latest tag.
- Reason: The latest tag can point to a new image with no record of the change.
- Source: https://docs.aws.amazon.com/AmazonECS/latest/developerguide/security-tasks-containers.html

### Check

- Resource type: aws_ecs_task_definition
- Attribute keys: container_N_image
- Pass: The image contains @, or the tag after the last slash is not latest.
- Fail: The image has no @ and has no tag after the last slash.
- Fail: The image has no @ and the tag is latest.
- Note: A colon before the last slash is a registry port, not a tag.

## SWL-ECS-004

- ID: SWL-ECS-004
- Severity: medium
- Statement: A service runs at least two tasks.
- Reason: One task is a single place of failure.
- Source: https://docs.aws.amazon.com/wellarchitected/latest/reliability-pillar/design-your-workload-to-withstand-component-failures.html

### Check

- Resource type: aws_ecs_service
- Attribute keys: desired_count
- Pass: The integer value is 2 or more.
- Fail: The key is absent.
- Fail: The value is not an integer.
- Fail: The integer is less than 2.

## SWL-ECS-005

- ID: SWL-ECS-005
- Severity: medium
- Statement: A service uses subnets in at least two Availability Zones.
- Reason: One Availability Zone is a single place of failure.
- Source: https://docs.aws.amazon.com/wellarchitected/latest/reliability-pillar/design-your-workload-to-withstand-component-failures.html

### Check

- Resource type: aws_ecs_service
- Link relation: uses
- Link target type: aws_subnet
- Resource type: aws_subnet
- Attribute keys: availability_zone
- Pass: The linked subnets use two or more Availability Zones.
- Fail: The linked subnets use one Availability Zone.
- Fail: A linked subnet has an empty availability_zone value.
- Skip: The check does not apply when the service has no subnet link.

## SWL-ECS-006

- ID: SWL-ECS-006
- Severity: high
- Statement: A container does not use privileged mode.
- Reason: A privileged container has root access to the host.
- Source: https://docs.aws.amazon.com/AmazonECS/latest/developerguide/security-tasks-containers.html

### Check

- Resource type: aws_ecs_task_definition
- Attribute keys: container_count
- Attribute keys: container_N_privileged
- Pass: container_count is a decimal integer of 1 or more.
- Pass: Each privileged value is false, or the key is absent.
- Fail: container_count is absent or is not an integer of 1 or more.
- Fail: A privileged value is true or any other text.
- Note: N goes from 1 to container_count.
- Note: An absent key means that the task definition does not set the value.
- Note: ECS does not use privileged mode when the value is not set.

## SWL-ECS-007

- ID: SWL-ECS-007
- Severity: medium
- Statement: A container has a read-only root file system.
- Reason: A read-only root file system stops a change to the container files at run time.
- Source: https://docs.aws.amazon.com/AmazonECS/latest/developerguide/security-tasks-containers.html

### Check

- Resource type: aws_ecs_task_definition
- Attribute keys: container_count
- Attribute keys: container_N_readonly_root_filesystem
- Pass: container_count is a decimal integer of 1 or more.
- Pass: Each readonly_root_filesystem value is true.
- Fail: container_count is absent or is not an integer of 1 or more.
- Fail: A value is absent, false, or any other text.
- Note: N goes from 1 to container_count.
- Note: An absent key means that the task definition does not set the value.
- Note: ECS uses a writable root file system when the value is not set.
