#!/usr/bin/env bash
# Check the format of each golden Terraform root and validate it.
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export TF_IN_AUTOMATION=1 TF_PLUGIN_CACHE_DIR="$work/providers"
mkdir -p "$TF_PLUGIN_CACHE_DIR"
cp -R internal/generate/testdata/golden "$work/roots"
terraform fmt -check -diff -recursive "$work/roots"
roots="$(find "$work/roots" -name providers.tf -exec dirname {} \; | sort)"
if [ -z "$roots" ]; then
  echo "There is no golden Terraform root." >&2
  exit 1
fi
while IFS= read -r root; do
  terraform -chdir="$root" init -input=false -backend=false
  terraform -chdir="$root" validate
  # Keep one copy of the modules on disk at a time.
  rm -rf "$root/.terraform"
done <<<"$roots"
