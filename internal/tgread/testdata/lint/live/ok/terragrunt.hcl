include "root" {
  path   = find_in_parent_folders("root.hcl")
  expose = true
}
terraform {
  source = "../../mod"
}
locals {
  env  = include.root.locals.env
  r    = read_terragrunt_config("../reads.hcl")
  home = get_env("GS_LINT_FIXTURE_UNSET", "default")
}
generate "x" {
  path      = "x.tf"
  if_exists = "overwrite"
  contents  = "locals {}"
}
dependency "u" {
  config_path  = "../up"
  mock_outputs = { id = "m" }
}
inputs = {
  in = "${local.r.dependency.u.outputs.id}${dependency.u.outputs.id}${local.env}${local.home}"
}
