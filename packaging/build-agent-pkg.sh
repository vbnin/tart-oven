#!/bin/bash
# Build a macOS installer package for the Tart guest agent.
#
#   ./packaging/build-agent-pkg.sh
#
# Downloads the official openai/tart-guest-agent release, verifies its checksum,
# and wraps the binary, exactly as downloaded, in a PKG installer.
#
# The package is intentionally unsigned and never notarized. 'sudo installer' and
# Install Agent do not check Gatekeeper, and only a quarantined copy opened by
# double click shows the unidentified-developer warning. The binary keeps its
# upstream Cirrus Labs signature, so the VM sees Cirrus Labs as the developer.
# Always rebuilds and overwrites packaging/build/; build-pkg.sh reuses that output.
#
# The resulting tart-guest-agent-<version>.pkg installs:
#   /usr/local/bin/tart-guest-agent
#   /Library/LaunchDaemons/org.cirruslabs.tart-guest-daemon.plist   (--run-daemon --run-rpc: exec and IP service, from boot)
#   /Library/LaunchAgents/org.cirruslabs.tart-guest-agent.plist     (--run-vdagent: clipboard, at login)
# and loads both launchd jobs. Unlike upstream's own layout, exec is served by the
# root daemon, so Tart Oven can run commands before anyone has logged in.
set -euo pipefail

export COPYFILE_DISABLE=1

cd "$(dirname "$0")/.."   # repo root
REPO="$(pwd)"

AGENT_VERSION="${AGENT_VERSION:-0.15.0}"
PKG_ID="com.tartoven.guest-agent"
BUILD_DIR="${BUILD_DIR:-$REPO/packaging/build}"
mkdir -p "$BUILD_DIR"

OUT_PKG="$BUILD_DIR/tart-guest-agent-${AGENT_VERSION}.pkg"
OUT_LICENSE="$BUILD_DIR/tart-guest-agent-LICENSE.txt"

echo ""
echo "==> Downloading tart-guest-agent ${AGENT_VERSION}…"
TEMP_DIR="$(mktemp -d)"
PAYLOAD_MOUNT=""
cleanup() {
    if [ -n "$PAYLOAD_MOUNT" ]; then
        hdiutil detach -quiet "$PAYLOAD_MOUNT" 2>/dev/null || true
    fi
    rm -rf "$TEMP_DIR"
}
trap cleanup EXIT

TARBALL_URL="https://github.com/openai/tart-guest-agent/releases/download/v${AGENT_VERSION}/tart-guest-agent-darwin-all.tar.gz"
CHECKSUM_URL="https://github.com/openai/tart-guest-agent/releases/download/v${AGENT_VERSION}/tart-guest-agent_${AGENT_VERSION}_checksums.txt"

curl -fsSL -o "$TEMP_DIR/tart-guest-agent.tar.gz" "$TARBALL_URL"
curl -fsSL -o "$TEMP_DIR/checksums.txt" "$CHECKSUM_URL"

echo "==> Verifying checksum…"
cd "$TEMP_DIR"
EXPECTED_SHA=$(grep "tart-guest-agent-darwin-all.tar.gz" checksums.txt | awk '{print $1}')
ACTUAL_SHA=$(shasum -a 256 tart-guest-agent.tar.gz | awk '{print $1}')
if [ "$EXPECTED_SHA" != "$ACTUAL_SHA" ]; then
    echo "error: checksum mismatch" >&2
    echo "  expected: $EXPECTED_SHA" >&2
    echo "    actual: $ACTUAL_SHA" >&2
    exit 1
fi
echo "    OK: $ACTUAL_SHA"

echo "==> Extracting…"
tar xzf tart-guest-agent.tar.gz
if [ ! -f tart-guest-agent ]; then
    echo "error: tarball did not contain tart-guest-agent binary" >&2
    exit 1
fi
if [ ! -f LICENSE ]; then
    echo "warning: tarball did not contain LICENSE; continuing without it" >&2
fi

# Copy LICENSE to build output
if [ -f LICENSE ]; then
    cp LICENSE "$OUT_LICENSE"
fi

echo "==> Assembling payload…"
PAYLOAD_ROOT="$TEMP_DIR/payload-root"
mkdir -p "$PAYLOAD_ROOT/usr/local/bin"
install -m 755 tart-guest-agent "$PAYLOAD_ROOT/usr/local/bin/tart-guest-agent"

SCRIPTS_DIR="$TEMP_DIR/scripts"
mkdir -p "$SCRIPTS_DIR"

# The postinstall writes both launchd plists and (re)loads the jobs; it lives in
# its own file so it can be tested (guest_agent_postinstall_test.go).
install -m 755 "$REPO/packaging/guest-agent-postinstall.sh" "$SCRIPTS_DIR/postinstall"

# Strip xattrs
xattr -rc "$PAYLOAD_ROOT" 2>/dev/null || true
xattr -rc "$SCRIPTS_DIR" 2>/dev/null || true

# Re-stage through UDF if protected xattrs remain
PKG_ROOT="$PAYLOAD_ROOT"
if [ -n "$(xattr -lr "$PAYLOAD_ROOT" 2>/dev/null)" ]; then
    echo "==> Re-staging payload without extended attributes…"
    PAYLOAD_IMAGE="$TEMP_DIR/payload.iso"
    PAYLOAD_MOUNT="$TEMP_DIR/payload-mount"
    mkdir -p "$PAYLOAD_MOUNT"
    hdiutil makehybrid -quiet -o "$PAYLOAD_IMAGE" "$PAYLOAD_ROOT" -udf -udf-volume-name AGENT_PAYLOAD
    hdiutil attach -quiet -nobrowse -mountpoint "$PAYLOAD_MOUNT" "$PAYLOAD_IMAGE"
    PKG_ROOT="$PAYLOAD_MOUNT"
fi

echo "==> Running pkgbuild…"
echo ""
echo "NOTE: building an intentionally UNSIGNED package. 'sudo installer' (and Install Agent)"
echo "      work fine. Double-clicking a quarantined copy in a guest's Finder may show an"
echo "      unidentified-developer warning. The binary keeps its upstream Cirrus Labs signature."
echo ""

pkgbuild \
    --root "$PKG_ROOT" \
    --identifier "$PKG_ID" \
    --version "$AGENT_VERSION" \
    --scripts "$SCRIPTS_DIR" \
    --install-location "/" \
    "$OUT_PKG"

PAYLOAD_FILES=$(pkgutil --payload-files "$OUT_PKG")
if printf '%s\n' "$PAYLOAD_FILES" | grep -Eq '(^|/)\._'; then
    echo "error: package payload contains AppleDouble entries:" >&2
    printf '%s\n' "$PAYLOAD_FILES" | grep -E '(^|/)\._' >&2
    exit 1
fi
if ! printf '%s\n' "$PAYLOAD_FILES" | grep -Fqx "./usr/local/bin/tart-guest-agent"; then
    echo "error: package payload is missing ./usr/local/bin/tart-guest-agent" >&2
    exit 1
fi

if [ -n "$PAYLOAD_MOUNT" ]; then
    hdiutil detach -quiet "$PAYLOAD_MOUNT"
    PAYLOAD_MOUNT=""
fi

echo "==> PKG built: $OUT_PKG"

echo ""
echo "==> Done: $OUT_PKG"
if [ -f "$OUT_LICENSE" ]; then
    echo "    License: $OUT_LICENSE"
fi
echo "    Install inside a guest: sudo installer -pkg \"<path>\" -target /"
