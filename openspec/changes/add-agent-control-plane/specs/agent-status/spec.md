# agent-status

## ADDED Requirements

### Requirement: Unified queries
Codex, dashboards and fleet views SHALL query one versioned status API with source freshness.

#### Scenario: Unified queries
- **WHEN** an external source is unavailable
- **THEN** the API retains timestamped last observation and marks it stale/unknown

### Requirement: Idempotent projection
Duplicate events SHALL NOT duplicate records or accounting.

#### Scenario: Idempotent projection
- **WHEN** an event is redelivered after restart
- **THEN** state and usage remain unchanged
