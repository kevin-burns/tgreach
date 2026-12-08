include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/modules/app"
}
dependency "db" {
  config_path  = values.db_path
  mock_outputs = { arn = "a" }
}
inputs = {
  name      = "x"
  table_arn = dependency.db.outputs.arn
}
