# Lustre: what this lab teaches

Lustre separates metadata services from object storage and exposes one filesystem to clients. The lab uses one combined server with distinct MDT and OST disks and two Linux clients.

A file written on one client and read with the same hash on the other demonstrates shared data access. This setup uses TCP and a single server, so the result says nothing about RDMA performance or server failover. Keep the CSI client’s mount ownership separate from a manual mount.

## A concrete trace

VM130 holds the metadata and object targets; clients 131 and 132 see /mnt/lustre. Write nonempty random bytes on one client and hash them on both, then reverse the writer. Remove only those named files, leaving the shared filesystem intact.

## Follow the implementation

Start with [bin/lustre-server-up.sh](../../../bin/lustre-server-up.sh), then run the [hands-on lab](lab.md).

[Technology index](../README.md) · [Current validation record](../../validation-2026-11-06.md)
