include "root" {
  path   = find_in_parent_folders("root.hcl")
  expose = true
}
locals {
  mods = include.root.locals.modules_dir
}
terraform {
  source = "${local.mods}//vpc"
}
inputs = { cidr = "10.3.0.0/16" }
