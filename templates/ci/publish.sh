#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
# The bash of macOS goes on after a failed [[ ]], so every check ends here.
stop() { echo "$1" >&2; exit 1; }
engine=${ENGINE:-docker}
meta=${METADATA:-build.json}
tag=$(jq -er '.tag' "$meta")
[[ $tag == "${TAG:?expected build tag}" ]] || stop "TAG must be the tag of the tested build, $tag, not '$TAG'"
[[ $tag =~ ^([^@]+):[a-zA-Z0-9_.-]+$ ]] || stop "The tag must look like example.org/team/api:build-1, with only letters, digits and _ . - after the colon and without @, not '$tag'"
repo=${tag%:*}
[[ $("$engine" image inspect "$tag" --format '{{.Id}}') == "$(jq -er .id "$meta")" ]] || { echo 'Build identity changed' >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if [[ $engine == podman ]]; then
  opts=(--digestfile "$tmp/digest")
  if [[ $repo == 127.0.0.1:5015/* ]]; then opts+=(--tls-verify=false); fi
  "$engine" push "${opts[@]}" "$tag"
  digest=$(cat "$tmp/digest")
else
  "$engine" push "$tag" | tee "$tmp/push" >&2
  digest=$(awk '$2=="digest:" {print $3}' "$tmp/push")
fi
[[ $digest =~ ^sha256:[a-f0-9]{64}$ ]] || { echo 'Missing platform digest' >&2; exit 1; }
ref="$repo@$digest"
jq --arg image "$ref" '.+{image:$image}' "$meta" > "$tmp/release"
mv "$tmp/release" "$meta"
printf '%s\n' "$ref"
