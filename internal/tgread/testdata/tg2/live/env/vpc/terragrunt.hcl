include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/modules//vpc"
}
inputs = { cidr = "10.0.0.0/16" }
