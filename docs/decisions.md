# Current decisions

- Keep one repository and independently runnable exercises. Move documentation into technology folders; leave implementation in its established paths.
- Keep only implemented exercises. Remove planned-only profiles and readiness surveys from the supported surface; preserve earlier research through Git history.
- Adopt VMs 100–102 and existing shared operators. Do not recreate the cluster to run a tutorial.
- Use SQLite for this lab's Temporal development server. NetBox, Nautobot and Peering Manager retain their application-required databases; replacing those with SQLite is not implemented.
- Treat Hedgehog admission as an API test and netlab Fabric B as a forwarding test. Do not conflate them.
- Use software RDMA for verbs exercises; make no physical RoCE or InfiniBand performance claim.
- Keep the completed ATLAHS paired case study. Its full quick test exceeded the 8 GiB bound.
- Require independent validated archives before retiring stopped VM volumes. Same-volume snapshots do not meet that requirement.

See [validation](validation-2026-11-06.md) for results and [technology articles](technologies/README.md) for explanations.
