# cert-manager: what this lab teaches

cert-manager reconciles certificate requests and Secrets consumed by Kubernetes services. Webhook-serving components depend on valid certificates as well as reachable pods. The existing release is adopted.

Inspect certificate readiness and events, then connect that infrastructure to Hedgehog’s admission test. A rejected invalid object with a working webhook distinguishes policy enforcement from a TLS or connection failure. Do not replace shared issuers as part of a learning exercise.

## A concrete trace

The Hedgehog fabric-serving certificate is Ready and supplies its webhook Secret. A successful server-side request plus rejection of an invalid VLAN shows that admission can actually be reached. A certificate object existing without Ready status would not establish that path.

## Follow the implementation

Start with [versions.yaml](../../../versions.yaml), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
