# Kubernetes: what this lab teaches

Kubernetes reconciles declared resources against observed state. A Deployment requests pods; scheduling, image pulls and readiness determine whether those pods can serve. The existing three-node cluster is adopted by this project.

Start by connecting a pod’s status to its node and events. The examples here use separate namespaces and explicit cleanup. VM power, host storage and cluster applications remain different layers, even when one repository records them all.

## A concrete trace

Find an inference pod, its assigned node and the resource request that put it there. Then inspect its readiness independently of its Running phase. A model can still be loading inside a Running container, so the controller waits for serving readiness.

## Follow the implementation

Start with [platform/k8s](../../../platform/k8s), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
