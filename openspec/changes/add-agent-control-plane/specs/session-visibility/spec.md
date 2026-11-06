# session-visibility

## ADDED Requirements

### Requirement: Reusable roles
A fresh local Codex role session SHALL recover current context from the platform.

#### Scenario: Reusable roles
- **WHEN** networking is opened from its role directory
- **THEN** tasks, decisions, messages and PRs are retrieved

### Requirement: Native Herdr sessions
Remote terminal-backed agents SHALL run through r640 Herdr Core with team labels and stable relationship metadata.

#### Scenario: Native Herdr sessions
- **WHEN** the local Herdr client disconnects
- **THEN** remote approved work continues and reattachment does not dispatch a duplicate

### Requirement: Visible children
All delegated children SHALL be visible as real terminals or explicit transcript/status views.

#### Scenario: Visible children
- **WHEN** a runtime cannot report child lifecycle
- **THEN** that delegation path is disabled
