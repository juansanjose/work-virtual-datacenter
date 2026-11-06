# team-messaging Specification

## Purpose
Retain team and task conversations as durable platform records so a fresh role session can recover decisions, current work and its inbox after disconnection.

## Requirements

### Requirement: Durable conversation
Team and task messages SHALL survive client disconnects and be queryable by fresh role sessions.

#### Scenario: Durable conversation
- **WHEN** the operator opens a fresh team session
- **THEN** its inbox and current task context are available
