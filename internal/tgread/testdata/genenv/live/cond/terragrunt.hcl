include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/mod"
}
# get_env decides whether a resource exists: unreadable, never guessed.
generate "extra" {
  path      = "extra.tf"
  if_exists = "overwrite"
  contents  = <<EOF
%{ if get_env("GS_MAKE_IT", "") == "1" }
resource "terraform_data" "sometimes" {}
%{ endif }
EOF
}
