include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/mod"
}
# Seen on first contact with a public estate: two dependency blocks share a label. Terragrunt
# 1.2.3 warns; references use the last block, and both units stay in its DAG.
dependency "x" {
  config_path  = "../a"
  mock_outputs = { id = "a" }
}
dependency "x" {
  config_path  = "../b"
  mock_outputs = { id = "b" }
}
inputs = {
  in = dependency.x.outputs.id
}
