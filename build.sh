#!/usr/bin/env bash
set -euo pipefail

# Record the nearest tag at build time, even if the binary is moved elsewhere.
revision=$(git rev-parse HEAD)
if tag=$(git describe --tags --exact-match HEAD 2>/dev/null) && [[ -z $(git status --porcelain) ]]; then
    version="$tag $revision"
elif tag=$(git describe --tags --abbrev=0 HEAD 2>/dev/null); then
    version="(dev) $tag"
else
    version="(dev) $revision"
fi

# Hex keeps tag punctuation and spaces out of the Go build flag syntax.
stamp=$(printf '%s' "$version" | od -An -tx1 | tr -d ' \n')
case "${1:-build}" in
    build|install) exec go "${1:-build}" -tags "fbx_version_$stamp" . ;;
    *) echo "Usage: ./build.sh [build|install]" >&2; exit 1 ;;
esac
