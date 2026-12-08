include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//vpc"
}
inputs = {
  cidr = "10.10.0.0/16"
  tags = { team = "platform" }
}
