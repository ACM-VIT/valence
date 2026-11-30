#!/usr/bin/env bash
set -euo pipefail

repo=${1:?Usage: sync-labels.sh OWNER/REPO}
manifest="$(dirname "$0")/../labels.json"

jq -c '.[]' "$manifest" | while IFS= read -r entry; do
  name="$(jq -r '.name' <<<"$entry")"
  color="$(jq -r '.color' <<<"$entry")"
  description="$(jq -r '.description' <<<"$entry")"
  gh label create "$name" --repo "$repo" --color "$color" --description "$description" --force
done
