include "root" {
  path = find_in_parent_folders("root.hcl")
}
include "envcommon" {
  path   = "${dirname(find_in_parent_folders("root.hcl"))}/_envcommon/app.hcl"
  expose = true
}
locals {
  net = read_terragrunt_config(find_in_parent_folders("net_deps.hcl"))
}
inputs = {
  subnet_ids    = dependency.vpc.outputs.subnet_ids
  cache_subnets = local.net.dependency.vpc.outputs.subnet_ids
  name          = "app-${include.envcommon.inputs.vpc_id}"
}
