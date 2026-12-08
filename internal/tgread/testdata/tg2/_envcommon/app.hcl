locals {
  module_root = "${dirname(find_in_parent_folders("root.hcl"))}/modules"
}
terraform {
  source = "${local.module_root}//app"
}
dependency "vpc" {
  config_path = "${get_terragrunt_dir()}/../vpc"
  mock_outputs = { vpc_id = "v", subnet_ids = ["s"] }
}
inputs = {
  vpc_id = dependency.vpc.outputs.vpc_id
}
