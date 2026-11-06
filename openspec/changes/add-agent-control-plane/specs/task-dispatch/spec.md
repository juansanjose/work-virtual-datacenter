# task-dispatch

## ADDED Requirements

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
