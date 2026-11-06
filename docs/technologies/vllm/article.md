# vLLM: what this lab teaches

vLLM serves model inference behind an HTTP API. Our InferenceCapacity controller translates a manifest into a backend deployment and records observed readiness and capacity. Accepting a manifest is only the start: the model must load and generate a response.

This cluster has one usable T4 for these exercises. Run one backend at a time and release the resource through the controller so finalizers can clean it up. Measure latency with a fixed prompt, model and concurrency before comparing results.

## A concrete trace

The request names Qwen/Qwen2.5-0.5B-Instruct and asks for one GPU. Check the CR generation, ready worker count and models endpoint before issuing a completion. Delete the request through the controller and confirm the deployment and service disappear.

## Follow the implementation

Start with [internal/capacity](../../../internal/capacity), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
