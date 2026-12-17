#!/usr/bin/env bash
# Rebuild the frontend and copy it into backend/internal/webui/dist, where the
# backend embeds it. Run and commit before pushing frontend changes.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
(cd "$ROOT/frontend" && pnpm build)
rm -rf "$ROOT/backend/internal/webui/dist"
cp -R "$ROOT/frontend/dist" "$ROOT/backend/internal/webui/dist"
echo "embedded frontend updated"
