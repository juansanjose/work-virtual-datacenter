# task-dispatch Specification

## Purpose
Define approved bounded execution, dependency checks, runtime metadata readiness, recurring read-only policies and restart reconciliation of existing jobs.

## Requirements

### Requirement: Automated runtime metadata readiness
An initially operator-validated pinned runtime SHALL refresh direct Nous model availability and finite token prices without inference. Refresh SHALL preserve original inference evidence, honor the current operator gate and refuse dispatch on failed or expired metadata. A timer SHALL retry transient failures.

#### Scenario: Metadata recovers after a provider outage
- **WHEN** the fixed provider and both configured models become available again with valid prices and the same approved image
- **THEN** automatic metadata validation clears its failure and renews readiness without approving a different runtime or starting model calls

### Requirement: Separate runtime authorization from refresh metadata
Refresh metadata SHALL be stored separately from operator-owned authorization and executor settings. Refresh SHALL never rewrite those operator files. Changed catalog prices SHALL require an operator configuration update before metadata readiness can be renewed.

#### Scenario: Operator revokes authorization during a refresh
- **WHEN** the operator disables the gate while a metadata refresh is committing
- **THEN** the disabled gate remains unchanged and new dispatch is refused even if the metadata write succeeds

### Requirement: Approved recurring read-only checks
Standing health checks SHALL run at most once per UTC 15-minute interval and domain reports at most once per UTC day, only after operator approval of their immutable policy. They SHALL inspect persisted facts without authorizing implementation or deployment, preserve unknown or stale telemetry, and publish findings to the team inbox. Platform pause SHALL stop these checks.

#### Scenario: Restart or duplicate scheduler tick
- **WHEN** the service restarts or receives repeated ticks in the same approved interval
- **THEN** one persisted check result and at most one corresponding inbox message exist for that policy and interval

### Requirement: Approved dispatch
The scheduler SHALL execute only specification-bound approved tasks with satisfied dependencies and available limits.

#### Scenario: Approved dispatch
- **WHEN** a task lacks approval or a dependency is unfinished
- **THEN** no worker starts

### Requirement: Recovery
Restart reconciliation SHALL preserve external execution and publication identity.

#### Scenario: Recovery
- **WHEN** the coordinator restarts during a task
- **THEN** the existing runtime and PR are reconciled before a retry
