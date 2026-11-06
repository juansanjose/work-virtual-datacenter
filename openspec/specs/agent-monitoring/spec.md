# agent-monitoring Specification

## Purpose
Define fleet, spending, PR delivery and infrastructure observations in the existing Grafana stack, with bounded metric labels and explicit observation freshness.

## Requirements

### Requirement: Existing Grafana
Infrastructure Grafana SHALL show fleet, usage, PR delivery and platform/lab health.

#### Scenario: Existing Grafana
- **WHEN** a check fails or an agent becomes stale
- **THEN** the corresponding dashboard reflects that observation within the documented refresh window

### Requirement: Bounded metrics
Prometheus metrics SHALL avoid unbounded task/session/PR labels.

#### Scenario: Bounded metrics
- **WHEN** new tasks are added
- **THEN** series cardinality remains bounded by configured teams/models/states
