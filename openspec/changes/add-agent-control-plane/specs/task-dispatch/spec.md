# task-dispatch

## ADDED Requirements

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
