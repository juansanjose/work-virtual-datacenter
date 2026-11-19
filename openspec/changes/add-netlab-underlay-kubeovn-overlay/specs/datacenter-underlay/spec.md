# Spec Delta

## Purpose

Provide a reproducible routed datacenter fabric that carries workload transport and exposes realistic network failure behavior.

## ADDED Requirements

### Requirement: Reproducible routed fabric
The lab SHALL provide two spines and two leaves, with each leaf connected to both spines, and independently routed worker access subnets. Fabric adjacencies SHALL use eBGP unnumbered, a shared spine ASN, unique leaf ASNs and ECMP; leaves SHALL NOT provide transit between spines. Versioned desired state SHALL define topology, addressing, routing and resource ownership.

#### Scenario: Fabric validation
- **WHEN** the approved lab topology is instantiated
- **THEN** all intended routing adjacencies establish and access prefixes have the expected equal-cost paths through the spines
- **AND** inventory identifies every node, interface, prefix and owner
- **AND** each leaf peers with both spines and no leaf-to-leaf or spine-to-spine data link exists

#### Scenario: No leaf transit
- **WHEN** a leaf-to-spine uplink fails
- **THEN** leaf-originated traffic uses a surviving direct spine uplink and other leaves do not provide a transit detour between spines

### Requirement: Fabric dependent workload transport
Inter-leaf workload transport SHALL traverse the routed fabric. Management connectivity SHALL NOT supply an alternate workload transport path.

#### Scenario: All fabric paths removed
- **WHEN** every fabric path between worker access subnets is disabled
- **THEN** cross-leaf workload transport fails while out-of-band administration remains available
- **AND** no host bridge, hypervisor route or management interface carries successful replacement transport

### Requirement: Measured routing resilience
The fabric SHALL retain cross-leaf reachability following a single spine or uplink failure and restore forwarding within 30 seconds of fault injection.

#### Scenario: One spine lost
- **WHEN** one spine is stopped during a continuous cross-leaf probe
- **THEN** probes recover within 30 seconds through the surviving spine and evidence records loss, convergence and the changed route

### Requirement: Safe lifecycle and observable state
The lab SHALL publish timestamped route, adjacency, interface and probe evidence. Teardown SHALL remove only lab-owned resources and preserve management connectivity.

#### Scenario: Recreation and cleanup
- **WHEN** the same revision is destroyed and recreated
- **THEN** the same network behavior is validated and unrelated host networking remains unchanged
- **AND** missing or stale telemetry is reported as unknown
