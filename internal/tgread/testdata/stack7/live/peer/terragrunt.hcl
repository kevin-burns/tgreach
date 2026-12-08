include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/modules/app"
}
dependency "core" {
  config_path  = ".."
  mock_outputs = { db = { arn = "a" } }
}
inputs = {
  name      = "peer"
  table_arn = dependency.core.outputs.db.arn
}
