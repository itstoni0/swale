# Network

A VPC is a virtual private cloud.
IPv4 is Internet Protocol version 4.
A NAT gateway translates network addresses.
CIDR is Classless Inter-Domain Routing.
DNS is the Domain Name System.
These rules grade VPCs, subnets, route tables, NAT gateways, and security groups.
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

## SWL-NET-006

- ID: SWL-NET-006
- Severity: critical
- Statement: A security group does not allow `0.0.0.0/0` or `::/0` on a database port.
- Reason: An open database port lets any host on the internet try to connect to the data.
- Source: https://docs.aws.amazon.com/securityhub/latest/userguide/ec2-controls.html

### Check

- Resource type: aws_security_group
- Attribute keys: ingress_rule_count
- Attribute keys: ingress_N_protocol
- Attribute keys: ingress_N_from_port
- Attribute keys: ingress_N_to_port
- Attribute keys: ingress_N_source
- Pass: No ingress entry with source `0.0.0.0/0` or `::/0` includes a database port.
- Fail: An ingress entry with source `0.0.0.0/0` or `::/0` includes a database port.
- Fail: The ingress_rule_count key is absent or is not a whole number.
- Fail: An ingress entry up to the count has no source.
- Note: The database ports are 1433, 1521, 3306, 5432, 5439, 6379, 9200, 11211, and 27017.
- Note: Protocol tcp or 6 uses the port range.
- Note: Protocol -1 includes all ports.
- Note: A tcp entry with no from_port or no to_port includes all ports.

## SWL-NET-007

- ID: SWL-NET-007
- Severity: high
- Statement: A security group does not allow `0.0.0.0/0` or `::/0` on an admin port.
- Reason: An open admin port lets any host on the internet try to sign in to a server.
- Source: https://docs.aws.amazon.com/securityhub/latest/userguide/ec2-controls.html
- Benchmark: CIS AWS Foundations Benchmark v5.0.0, control 5.3, https://www.cisecurity.org/benchmark/amazon_web_services

### Check

- Resource type: aws_security_group
- Attribute keys: ingress_rule_count
- Attribute keys: ingress_N_protocol
- Attribute keys: ingress_N_from_port
- Attribute keys: ingress_N_to_port
- Attribute keys: ingress_N_source
- Pass: No ingress entry with source `0.0.0.0/0` or `::/0` includes an admin port.
- Fail: An ingress entry with source `0.0.0.0/0` or `::/0` includes an admin port.
- Fail: The ingress_rule_count key is absent or is not a whole number.
- Fail: An ingress entry up to the count has no source.
- Note: The admin ports are 22 and 3389.
- Note: The protocol and port notes of SWL-NET-006 also apply.

## SWL-NET-008

- ID: SWL-NET-008
- Severity: high
- Statement: A default security group has no ingress rule and no egress rule.
- Reason: A resource that uses the default group by mistake then gets no network access.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/default-security-group.html
- Benchmark: CIS AWS Foundations Benchmark v5.0.0, control 5.5, https://www.cisecurity.org/benchmark/amazon_web_services

### Check

- Resource type: aws_security_group
- Attribute keys: group_name
- Attribute keys: ingress_rule_count
- Attribute keys: egress_rule_count
- Pass: ingress_rule_count is 0 and egress_rule_count is 0.
- Fail: A count is not 0.
- Fail: A count key is absent.
- Skip: The check does not apply to a group with a group_name other than default.

## SWL-NET-009

- ID: SWL-NET-009
- Severity: medium
- Statement: A database subnet has no route to an internet gateway.
- Reason: A route to an internet gateway lets a database become public with one setting change.
- Source: https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_VPC.WorkingWithRDSInstanceinaVPC.html

### Check

- Resource type: aws_db_subnet_group
- Link relation: uses
- Link target type: aws_subnet
- Resource type: aws_subnet
- Link relation: member_of
- Link target type: aws_vpc
- Resource type: aws_route_table
- Attribute keys: main
- Attribute keys: route_count
- Attribute keys: route_N_target
- Link relation: uses
- Link target type: aws_subnet
- Link relation: member_of
- Link target type: aws_vpc
- Pass: The route table of the subnet has no route_N_target that starts with igw-.
- Fail: A route_N_target of that route table starts with igw-.
- Fail: The subnet has no route table, or the route table has no route_count key.
- Skip: The check does not apply to a subnet that no DB subnet group uses.
- Note: A database subnet is a subnet that a DB subnet group uses.
- Note: The route table of a subnet is the table that uses the subnet.
- Note: When no table uses the subnet, it is the table of its VPC with main true.

## SWL-NET-010

- ID: SWL-NET-010
- Severity: low
- Statement: A VPC has DNS host names and DNS support on.
- Reason: Private DNS names for VPC endpoints and private hosted zones need both settings.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/AmazonDNS-concepts.html

### Check

- Resource type: aws_vpc
- Attribute keys: enable_dns_hostnames
- Attribute keys: enable_dns_support
- Pass: Both values are true.
- Fail: A value is false.
- Fail: A key is absent.

## SWL-NET-011

- ID: SWL-NET-011
- Severity: medium
- Statement: A VPC has an active flow log.
- Reason: Without a flow log, you cannot find out which traffic reached a resource.
- Source: https://docs.aws.amazon.com/vpc/latest/userguide/flow-logs.html
- Benchmark: CIS AWS Foundations Benchmark v5.0.0, control 3.7, https://www.cisecurity.org/benchmark/amazon_web_services

### Check

- Resource type: aws_vpc
- Attribute keys: flow_log_count
- Attribute keys: flow_log_N_status
- Pass: A flow_log_N_status value up to the count is ACTIVE.
- Fail: No flow_log_N_status value up to the count is ACTIVE.
- Fail: The flow_log_count key is absent or is not a whole number.
