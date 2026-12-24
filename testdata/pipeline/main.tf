# scripts/pipeline-test.sh and the CI job pipeline use this root.
# terraform_data is a part of Terraform, so this root needs no provider and no cloud.
resource "terraform_data" "kept" {
  input = "kept"
}

resource "terraform_data" "note" {
  input = "one"
}
