# agent-approvals

## ADDED Requirements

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
