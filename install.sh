#!/usr/bin/env bash
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALL_DIR="${PACE_INSTALL_DIR:-$HOME/.local/bin}"

mkdir -p "$INSTALL_DIR"

echo "Building pace..."
(
  cd "$REPO_DIR"
  go build -trimpath -ldflags="-s -w" -o "$INSTALL_DIR/pace" ./cmd/pace
)

echo "Installed: $INSTALL_DIR/pace"
"$INSTALL_DIR/pace" version
