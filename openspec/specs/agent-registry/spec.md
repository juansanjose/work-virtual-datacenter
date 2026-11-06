# agent-registry Specification

## Purpose
Define durable agent identities, parent and task relationships, runtime metadata and lifecycle observations so remote execution can be reconciled without inventing success.

## Requirements

### Requirement: Registered hierarchy
Every agent and child SHALL be registered before execution with stable identity, parent/root-task references and runtime metadata.

#### Scenario: Registered hierarchy
- **WHEN** a child is requested
- **THEN** registration precedes execution and the child is queryable

### Requirement: Freshness
The platform SHALL distinguish disconnected or stale observations from confirmed terminal outcomes.

#### Scenario: Freshness
- **WHEN** a heartbeat expires
- **THEN** the agent is stale and is not automatically duplicated
