#!/usr/bin/env bash
# Install the Go toolchain from the official tarball, pinned and checksum-verified.
#
# Not apt: Debian's candidate here is 1.24 while upstream stable is newer, and the
# plan's rule is that nothing gets installed without a pinned, verified version.
# The sha256 is fetched from go.dev's own release manifest rather than copied from
# anywhere else, so the check is against the publisher's own statement.
#
# usage: bin/install-go.sh [version]     (default in GO_VERSION below)
set -euo pipefail

GO_VERSION="${1:-1.27.3}"
ARCH="linux-amd64"
TARBALL="go${GO_VERSION}.${ARCH}.tar.gz"
DEST=/usr/local

echo "== fetching the release manifest =="
want=$(curl -fsS 'https://go.dev/dl/?mode=json' \
  | python3 -c "import json,sys;d=json.load(sys.stdin);print(next(f['sha256'] for v in d for f in v['files'] if f['filename']=='${TARBALL}'))")
echo "  expected sha256: ${want}"

echo "== downloading ${TARBALL} =="
cd /root/.cache
[ -f "$TARBALL" ] || curl -fsSL -o "$TARBALL" "https://go.dev/dl/${TARBALL}"
echo "  size: $(stat -c%s "$TARBALL") bytes"

echo "== verifying checksum =="
echo "${want}  ${TARBALL}" | sha256sum -c -

echo "== installing to ${DEST}/go =="
rm -rf "${DEST}/go"
tar -C "$DEST" -xzf "$TARBALL"

echo "== installed =="
"${DEST}/go/bin/go" version
echo "  PATH hint: export PATH=${DEST}/go/bin:\$PATH"
