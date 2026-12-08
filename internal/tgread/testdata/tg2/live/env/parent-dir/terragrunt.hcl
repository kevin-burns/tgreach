include "root" {
  path = find_in_parent_folders("root.hcl")
}
include "common" {
  path = "${dirname(find_in_parent_folders("root.hcl"))}/_envcommon/app.hcl"
}
terraform {
  source = "${get_parent_terragrunt_dir("root")}/modules//app"
}
dependency "vpc2" {
  config_path  = "${get_parent_terragrunt_dir("root")}/live/env/vpc"
  mock_outputs = { subnet_ids = ["s"] }
}
inputs = {
  cache_subnets = dependency.vpc2.outputs.subnet_ids
  name          = "pd"
}
