# Network

A VPC is a virtual private cloud.
IPv4 is Internet Protocol version 4.
A NAT gateway translates network addresses.
These rules grade VPCs, subnets, NAT gateways, and security groups.
Each check uses attributes that network discovery stores.

## SWL-NET-001

- ID: SWL-NET-001
- Severity: high
- Statement: A VPC is not the default VPC.
- Reason: The default VPC has a route from each subnet to the internet.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/default-vpc.html

### Check

- Resource type: aws_vpc
- Attribute keys: is_default
- Pass: The value is false.
- Fail: The value is true.
- Fail: The key is absent.

## SWL-NET-002

- ID: SWL-NET-002
- Severity: high
- Statement: A VPC has subnets in at least two Availability Zones.
- Reason: One Availability Zone is a single place of failure.
- Source: https://docs.aws.amazon.com/wellarchitected/latest/reliability-pillar/design-your-workload-to-withstand-component-failures.html

### Check

- Resource type: aws_subnet
- Attribute keys: availability_zone
- Link relation: member_of
- Link target type: aws_vpc
- Pass: Subnets that link to one VPC use two or more Availability Zones.
- Fail: Those subnets use one Availability Zone.
- Fail: A linked subnet has an empty availability_zone value.
- Skip: The check does not apply to a VPC with no subnet link.

## SWL-NET-003

- ID: SWL-NET-003
- Severity: medium
- Statement: A subnet does not assign a public IPv4 address at launch.
- Reason: A new host with a public address is open to the internet.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/subnet-public-ip.html

### Check

- Resource type: aws_subnet
- Attribute keys: map_public_ip_on_launch
- Pass: The value is false.
- Fail: The value is true.
- Fail: The key is absent.

## SWL-NET-004

- ID: SWL-NET-004
- Severity: medium
- Statement: NAT gateways in one VPC use at least two Availability Zones.
- Reason: One NAT gateway is a single place of failure for outbound traffic.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/nat-gateway-scenarios.html

### Check

- Resource type: aws_nat_gateway
- Link relation: member_of
- Link target type: aws_vpc
- Link relation: uses
- Link target type: aws_subnet
- Resource type: aws_subnet
- Attribute keys: availability_zone
- Pass: The NAT gateways in one VPC use subnets in two or more Availability Zones.
- Fail: Those NAT gateways use one Availability Zone.
- Fail: A NAT gateway has no subnet link.
- Skip: The check does not apply to a VPC with no NAT gateway.

## SWL-NET-005

- ID: SWL-NET-005
- Severity: high
- Statement: A default security group is not attached to a database, a service, or a load balancer.
- Reason: The default security group is shared by many resources.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/default-security-group.html

### Check

- Resource type: aws_security_group
- Resource field: id
- Attribute keys: group_name
- Resource type: aws_db_instance
- Attribute keys: security_group_N
- Resource type: aws_ecs_service
- Attribute keys: security_group_N
- Resource type: aws_lb
- Attribute keys: security_group_N
- Pass: No listed security_group_N value equals the id of a group named default.
- Fail: A security_group_N value equals the id of a group named default.
- Note: The group name value is the text default.
