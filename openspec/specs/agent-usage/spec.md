# agent-usage Specification

## Purpose
Account for implementation and delegated sessions once, preserve each session accounting day, and reserve affordable work before dispatch without hiding unknown cost.

## Requirements

### Requirement: Stable accounting day
Final reports and transcript replay SHALL retain the engine session's original accounting day, matching its cumulative ledger across UTC midnight.

#### Scenario: Session crosses midnight
- **WHEN** an engine session begins before UTC midnight and finishes after it
- **THEN** final reporting and later replay update the same cumulative usage record without changing its accounting day or duplicating charges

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
