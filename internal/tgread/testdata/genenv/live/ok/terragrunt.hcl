include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/mod"
}
# get_env inside a generated provider block (seen on first contact with a public estate):
# a value from the environment, read with a placeholder.
generate "extra" {
  path      = "extra.tf"
  if_exists = "overwrite"
  contents  = <<EOF
resource "terraform_data" "region" {
  input = "${get_env("TG_REGION", "eu-west-2")}"
}
EOF
}
