# agent-approvals Specification

## Purpose
Specify operator-only authorization for task intent and separately approved shared-lab deployment operations, including exact artifacts, actions, targets and expiry.

## Requirements

### Requirement: Operator authority
Only an authenticated operator SHALL approve task scope or protected actions.

#### Scenario: Operator authority
- **WHEN** a worker or MCP client attempts approval
- **THEN** authorization fails

### Requirement: Separate deployment
A merge SHALL NOT authorize shared-lab deployment.

#### Scenario: Separate deployment
- **WHEN** an agent PR merges
- **THEN** deployment remains blocked without exact artifact/action/target approval

#### Scenario: Changed or expired deployment operation
- **WHEN** the commit, SHA-256 artifact, action or explicit target set differs from the approved deployment digest, or its expiry has passed
- **THEN** authorization fails even if the implementation task and PR were approved
- **AND** only an authenticated operator can approve a new exact deployment intent
