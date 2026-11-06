# KubeRay and Ray Serve: what this lab teaches

KubeRay reconciles Ray cluster and service resources; Ray Serve runs the serving application on that runtime. Our controller uses RayService as an alternative backend for the same InferenceCapacity request.

The useful abstraction is the request contract, not a promise that every backend behaves identically. The Ray acceptance exercise must show a loaded model and successful inference, and must release the GPU afterward. It does not establish multi-node training or fleet-wide GPU packing.

## A concrete trace

The same capacity API chooses a Ray backend and creates a RayService. Inspect both the high-level request and the backend resource while it becomes ready. The acceptance test then exercises generated content through the service endpoint and removes the request.

## Follow the implementation

Start with [tests/acceptance/inference-capacity](../../../tests/acceptance/inference-capacity), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
