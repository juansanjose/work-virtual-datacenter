# agent-usage

## ADDED Requirements

### Requirement: Budget admission
The coordinator SHALL reserve estimated usage before dispatch and stop admissions when budget is unavailable.

#### Scenario: Budget admission
- **WHEN** concurrent tasks exceed the remaining allowance
- **THEN** only affordable tasks are admitted

### Requirement: Complete accounting
Usage SHALL include child agents and failed attempts without double counting cumulative reports.

#### Scenario: Complete accounting
- **WHEN** the same usage report is delivered twice
- **THEN** only one usage contribution is counted and unknown costs remain unknown
