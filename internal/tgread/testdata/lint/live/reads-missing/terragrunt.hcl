terraform {
  source = "../../mod"
}
locals {
  r = read_terragrunt_config("../reads-bad.hcl")
}
inputs = { in = local.r.dependency.u.outputs.id }
