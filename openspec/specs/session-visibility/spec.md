# session-visibility Specification

## Purpose
Define reusable local role context, native remote Herdr terminal relationships and bounded observable research delegation across coordinator and worker sessions.

## Requirements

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


### Requirement: Scoped managed research
Implementation tasks MAY authorize bounded read-only research in their approved scope. This permission SHALL bind to the task digest. The coordinator SHALL register children before inference, link their real Herdr parent, and account each child's own runtime session once.

#### Scenario: Permission is absent
- **WHEN** a worker without approved research permission requests a child
- **THEN** no child runtime is launched

#### Scenario: Research runs
- **WHEN** an admitted worker requests approved research
- **THEN** a read-only Qwen child receives captured source, at most 15 turns and 180 seconds, without the parent's writable checkout, shell, file tools or further delegation

#### Scenario: Runtime is uncertain
- **WHEN** a child or parent cannot be reconciled
- **THEN** its resource lease remains reserved and the same request ID is reconciled before another launch
