include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/modules/app"
}
dependency "db" {
  config_path  = try(values.db_path, ".")
  mock_outputs = { arn = "a" }
}
dependency "never" {
  config_path  = get_env("NOT_SET_ANYWHERE", "../nowhere")
  enabled      = try(values.peering, false)
  mock_outputs = { arn = "a" }
}
inputs = {
  name      = "app"
  table_arn = dependency.db.outputs.arn
}
