# ATLAHS: what this lab teaches

ATLAHS runs communication workloads through simulation backends. Simulated ranks describe a workload; they are not GPUs allocated on this host. The retained exercise compares LogGOPSim and htsim using the upstream paired case study.

The full quick test’s first AI case exceeded an 8 GiB cap. The smaller case study completed at that cap. Judge each simulator’s exit, its output and Docker’s OOM state together: an upstream wrapper returning zero is insufficient. No simulated result here is validated against physical cluster measurements.

## A concrete trace

The paired workload is llama_lgs_vs_htsim.bin. The script runs two htsim topologies and one LogGOPSim invocation under the same container cap. Inspect all three per-step exits and output files before comparing results; one completed backend cannot stand in for the others.

## Follow the implementation

Start with [simulation/atlahs](../../../simulation/atlahs), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
