# Spec Delta

## Purpose

Provide isolated Kubernetes workload networks whose inter-node traffic depends on the simulated datacenter fabric.

## ADDED Requirements

### Requirement: Overlay transport uses the fabric
The workload overlay SHALL use VXLAN encapsulation and select fabric-facing node addresses for cross-node tunnel endpoints and route tunnel traffic across the datacenter underlay.

#### Scenario: Cross-leaf workload communication
- **WHEN** pods on workers attached to different leaves exchange traffic
- **THEN** packet captures on leaf and spine data links show the corresponding tunnel flow
- **AND** management links carry no corresponding tunnel traffic

#### Scenario: Complete fabric partition
- **WHEN** all fabric paths between those leaves are removed
- **THEN** cross-leaf pod communication fails and returns after fabric restoration without overlay reconfiguration

### Requirement: Tenant isolation and permitted services
The overlay SHALL provide two isolated tenant networks, working DNS and Kubernetes Services within each tenant, and explicit policies for permitted cross-tenant traffic.

#### Scenario: Default isolation
- **WHEN** workloads in distinct tenant networks attempt communication without a permission rule
- **THEN** communication is denied while each tenant retains its permitted DNS and service access

#### Scenario: Explicit exception
- **WHEN** an approved policy permits a specific cross-tenant flow
- **THEN** that flow succeeds and other cross-tenant flows remain denied

### Requirement: Controlled external connectivity
Permitted workload egress SHALL traverse a designated fabric-connected gateway with an explicit source translation or return-routing policy. Unsolicited external ingress SHALL be denied unless explicitly configured.

#### Scenario: Egress path validation
- **WHEN** an allowed workload accesses a controlled external test endpoint
- **THEN** captures and return-path evidence show both directions through the approved gateway and fabric
- **AND** an external probe without an ingress permission cannot initiate a workload connection

### Requirement: Verified packet sizes and fault recovery
The overlay SHALL declare its supported pod MTU from the verified transport MTU and encapsulation overhead. Supported packet sizes SHALL work across leaves, and a single-spine failure SHALL restore cross-leaf workload connectivity within 30 seconds.

#### Scenario: Packet size boundary
- **WHEN** the largest supported non-fragmenting workload packets are sent across leaves
- **THEN** they arrive successfully and oversized probes produce an explicit diagnosable result rather than a silent black hole

#### Scenario: Fabric failover beneath overlay
- **WHEN** a spine fails during a cross-leaf workload probe
- **THEN** workload communication recovers within 30 seconds without reinstalling or reconfiguring the overlay

### Requirement: Auditable acceptance
Acceptance SHALL record configuration revisions, pinned software versions, node placement, timestamped probes, captures, isolation results and fault recovery. Unrun checks SHALL remain unknown.

#### Scenario: Review receipt
- **WHEN** the candidate is submitted for acceptance
- **THEN** an independent reviewer can trace every acceptance result to its exact configuration and test evidence

### Requirement: Cross-leaf virtual machine networking
The lab SHALL provide two KubeVirt guest VMs on distinct workers attached to distinct leaves. Their shared overlay subnet SHALL carry bidirectional guest traffic through VXLAN over the routed fabric, with stable guest addresses across restarts.

#### Scenario: Guest connectivity and tunnel proof
- **WHEN** vm-a and vm-b exchange ICMP, TCP and UDP traffic
- **THEN** guest-side probes succeed and fabric captures correlate inner guest addresses with the VXLAN VNI and outer worker fabric addresses
- **AND** recorded VMI placement proves the guests occupy distinct workers behind different leaves

#### Scenario: Guest restart
- **WHEN** either guest VM restarts
- **THEN** its allocated guest address remains unchanged and bidirectional connectivity recovers

#### Scenario: VM traffic follows fabric failures
- **WHEN** one spine fails and then all inter-leaf fabric paths are disabled in separate exercises
- **THEN** guest connectivity recovers within 30 seconds for the single-spine failure and fails during the complete partition
- **AND** restoring the fabric restores guest connectivity without reconfiguring guest networking or the overlay
