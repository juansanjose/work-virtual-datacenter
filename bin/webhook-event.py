#!/usr/bin/env python3
"""Craft a signed webhook event, the way GitHub would deliver one.

A deployment entry point that cannot be given a realistic event is a deployment entry point nobody
tests, so this exists to make the lab's events real: the same JSON shape, and an HMAC over the raw
body bytes with a secret from a file.

Usage:
  webhook-event.py --out ev.json --sig-out ev.sig --secret-file /srv/vdc/webhook-secret \
                   --commit <sha> --repo juansanjose/virtual-datacenter --pr 42 --merged --base main
  ... --ref refs/heads/topic          # a push event instead of a pull request
  ... --no-signature                  # an unsigned delivery
  ... --sign-with other-secret        # signed by somebody who does not hold the secret
"""

from __future__ import annotations

import argparse
import hashlib
import hmac
import json
import pathlib
import sys


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--sig-out")
    ap.add_argument("--secret-file")
    ap.add_argument("--sign-with")
    ap.add_argument("--no-signature", action="store_true")
    ap.add_argument("--repo", default="juansanjose/virtual-datacenter")
    ap.add_argument("--commit", default="")
    ap.add_argument("--pr", type=int, default=0)
    ap.add_argument("--merged", action="store_true")
    ap.add_argument("--base", default="main")
    ap.add_argument("--ref", default="")
    args = ap.parse_args()

    body: dict = {"repository": {"full_name": args.repo}}
    if args.ref:
        body["ref"] = args.ref
        body["after"] = args.commit
    else:
        body["pull_request"] = {
            "number": args.pr or 1,
            "merged": args.merged,
            "merge_commit_sha": args.commit,
            "base": {"ref": args.base},
        }
    raw = json.dumps(body, indent=2).encode()
    pathlib.Path(args.out).write_bytes(raw)

    if args.sig_out and not args.no_signature:
        secret = ""
        if args.secret_file:
            secret = pathlib.Path(args.secret_file).read_text().strip()
        elif args.sign_with:
            secret = args.sign_with
        if not secret:
            sys.exit("no secret to sign with")
        mac = hmac.new(secret.encode(), raw, hashlib.sha256).hexdigest()
        pathlib.Path(args.sig_out).write_text(f"sha256={mac}\n")
    print(f"{args.out}: {len(raw)} bytes, commit {args.commit[:12] or '(none)'}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
