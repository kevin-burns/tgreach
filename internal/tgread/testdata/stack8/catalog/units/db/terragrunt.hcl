include "root" {
  path = find_in_parent_folders("root.hcl")
}
include "env" {
  path   = find_in_parent_folders("env.hcl")
  expose = true
}
locals {
  env   = include.env.locals.env
  table = "${values.name}-${local.env}-tbl"
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/modules/db"
}
inputs = {
  name = local.table
}
