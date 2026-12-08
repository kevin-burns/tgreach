include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//iam_role"
}
inputs = {
  name = "lab-style-app"
}
