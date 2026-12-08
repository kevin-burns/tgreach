include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//topic"
}
inputs = {
  name = "lab-style-events"
}
