terraform {
  source = "../../mods/plain"
}
locals {
  outer = read_terragrunt_config("../cfg/outer.hcl")
}
inputs = { in = local.outer.locals.name }
