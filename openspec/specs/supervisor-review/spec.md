# supervisor-review Specification

## Purpose
Specify independent native Codex review of exact PR revisions, durable GitHub correction discussions and operator adoption of protected construction candidates.

## Requirements

### Requirement: Independent review
Native Codex SHALL review Hermes/DeepSeek-authored PRs and bind findings to exact head commits.

#### Scenario: Independent review
- **WHEN** a worker updates its PR
- **THEN** Codex reviews the new revision and prior readiness is invalid

#### Scenario: Approved base moves or formal approval is withdrawn
- **WHEN** the PR base differs from the immutable approved task base or the configured native reviewer's current exact-head approval has been dismissed
- **THEN** automatic merging is refused

### Requirement: Operator adoption of existing candidates
An operator SHALL be able to adopt an existing PR for native Codex review by binding its exact repository, base, head and specification scope. An imported review-only candidate SHALL NOT dispatch Hermes, reserve implementation allowance or automatically merge.

#### Scenario: Imported construction candidate requests changes
- **WHEN** Codex records findings on an operator-adopted candidate
- **THEN** the findings are published on GitHub and the candidate is blocked for operator correction
- **AND** subsequent review resumes the same native PR thread on the updated exact head

### Requirement: Correction discussion
Findings and author responses SHALL be recorded in GitHub review discussions.

#### Scenario: Correction discussion
- **WHEN** a finding remains unresolved after three rounds
- **THEN** the task is escalated instead of automatically merged
