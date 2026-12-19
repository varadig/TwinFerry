#!/usr/bin/env bash
# Usage: package.sh <version> <goos> <goarch> <bindir>
# Puts the programs of <bindir>, the licences and, on Windows, the portable
# marker into one archive under release/.
set -euo pipefail
version=$1 goos=$2 goarch=$3 bin=$4
name="TwinFerry-$version-$goos-$goarch"
stage="release/stage/$name"
mkdir -p "$stage/licenses"
cp "$bin"/* LICENSE THIRD_PARTY.md README.md "$stage/"

# The licences of every module compiled into the programs travel with them.
GOOS=$goos GOARCH=$goarch CGO_ENABLED=1 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}' \
    ./cmd/twinferry ./cmd/twinferry-sh | sort -u |
    while IFS='|' read -r module dir; do
        for file in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING*; do
            if [ -f "$file" ]; then
                cp "$file" "$stage/licenses/$(echo "$module" | tr '/' '_')-$(basename "$file")"
            fi
        done
    done

if [ "$goos" = windows ]; then
    : > "$stage/portable"
    (cd release/stage && 7z a -tzip -bd "../$name-portable.zip" "$name" >/dev/null)
else
    chmod +x "$stage"/TwinFerry "$stage"/twinferry-sh
    tar -C release/stage -czf "release/$name.tar.gz" "$name"
fi
