# Retirement: what happened to the seven stopped labs

Phase 11 asks for a cut-over and a clean-up of leftovers. This is that decision, with the measurement
that produced it. Short version: **nothing was destroyed, on purpose, and the archive is now a check
rather than a claim.**

```bash
make verify-retirement      # 61 assertions, read-only
make retire-labs            # dry run: what would be destroyed, what is refused and why
```

## The state being decided about

Seven VMs, all stopped, on the `lab-ssd` pool: `110 kovn-cp1`, `111 kovn-w1`, `112 kovn-w2`,
`113 kovn-tor` (the kube-ovn lab) and `120 kd-cp1`, `121 kd-w1`, `122 kd-w2` (the DRA/KubeVirt lab).
Fourteen ZFS snapshots at `@retire-20261104` back them up, and seven captured `qm config` files sit in
`recovered/vm-configs/`.

Measured, not assumed: the whole archive occupies **26.08 GiB** of thin volumes (12.36 the kube-ovn
lab, 13.72 the DRA lab), on a pool with **1.54 TB** free.

## The decision

**Keep the archive. Delete nothing.** The reasons, in the order that decided it:

1. **The cost of keeping it is ~1.6% of the pool, and zero RAM or CPU.** The VMs are stopped. The
   archive is not what is making the host tight, and the phases that are blocked are blocked on RAM,
   not disk.
2. **Deleting loses the only bootable copy.** A ZFS snapshot does not survive `zfs destroy` of the
   volume it belongs to, so destroying a VM destroys its archive in the same command. What survives is
   the config in git and the ability to rebuild from `inventory/lab.yaml`, which is not the same thing
   as being able to boot what actually existed.
3. **Half the set is not validated.** Both inventories required validation before deletion. The
   kube-ovn lab's replacement is demonstrably here (Fabric A's BGP, Fabric B's 35/35 acceptance, and
   the kube-ovn configuration in `/root/work/kube-ovn`). The DRA/KubeVirt lab's replacement is a
   capability the adopted cluster has (`resource.k8s.io/v1` on v1.36.5) that **nothing in this
   repository has exercised**. Deleting the validated half and keeping the other would leave an
   inventory that is half retired and half archived, which is harder to reason about than the state
   it replaces.

## What was done instead

The archive stopped being prose and became 61 assertions (`bin/verify-retirement.sh`, read-only):

| what it checks | why that check exists |
|---|---|
| every inventoried asset still exists, and is stopped | an inventory that describes VMs nobody has is a fiction |
| each disk and cloud-init volume exists on the pool | the archive is the volumes, not the names |
| each asset has both `@retire-20261104` snapshots, and the pool holds exactly 14 | a missing snapshot means that asset has no archive at all |
| the captured configuration is byte-identical to the live one | a stale capture reads like an archive while being worth nothing |
| the claimed disk sizes match the pool | the inventory's numbers are checked, not believed |
| no VM on the host is unclassified | this is what would catch a new lab appearing unnoticed |
| the adopted cluster (100-102) is still running | the audit must not be satisfiable by the wrong host state |

It is read-only on purpose: an audit that can repair what it audits cannot report on it.

`bin/retire-labs.sh` is the execution path if this decision is ever revisited. It refuses unless the
audit passes, refuses any asset without a `replacement_verified` path in the inventory, and refuses
100-102 outright. A dry run today reports 110-113 eligible as a unit and 120-122 refused with their
reason, and destroys nothing.

## What would change this

- a disk constraint that actually bites (none does: the blocked phases need RAM)
- a DRA exercise run from this repository against the adopted cluster, which would validate 120-122
- a decision that the kube-ovn lab is no longer a useful fallback, which is the one thing it still is

When that happens: `bin/retire-labs.sh --apply <ids>`, then set `state: retired` on those assets and
re-run the audit, which will then expect them to be absent.

## The trap worth remembering

A snapshot is not a backup of a volume you are about to delete. `zfs destroy lab-ssd/vm-113-disk-0`
takes `@retire-20261104` with it, silently, because the snapshot belongs to the volume. Any retirement
step has to decide about the snapshot in the same breath as the volume, and the archive note in
`inventory/retirement.yaml` says so where someone deleting will look.