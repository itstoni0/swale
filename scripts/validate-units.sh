#!/usr/bin/env bash
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export TG_TF_PATH=terraform TF_IN_AUTOMATION=1
export TF_PLUGIN_CACHE_DIR="$work/providers"
mkdir -p "$TF_PLUGIN_CACHE_DIR"
cp -R internal/generate/testdata/golden "$work/units"
while IFS= read -r unit; do
  (
    cd "$(dirname "$unit")"
    terragrunt init -input=false -backend=false
    terragrunt validate
    # Keep one provider installation on disk at a time in this temporary copy.
    rm -rf .terragrunt-cache
  )
done < <(find "$work/units" -name terragrunt.hcl | sort)
