# supervisor-review

## ADDED Requirements

### Requirement: Independent review
Native Codex SHALL review Hermes/DeepSeek-authored PRs and bind findings to exact head commits.

#### Scenario: Independent review
- **WHEN** a worker updates its PR
- **THEN** Codex reviews the new revision and prior readiness is invalid

### Requirement: Correction discussion
Findings and author responses SHALL be recorded in GitHub review discussions.

#### Scenario: Correction discussion
- **WHEN** a finding remains unresolved after three rounds
- **THEN** the task is escalated instead of automatically merged
