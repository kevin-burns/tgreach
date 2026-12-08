include "root" {
  path = find_in_parent_folders("root.hcl")
}
locals {
  table = "${values.name}-tbl"
}
terraform {
  source = "github.com/acme/catalog//modules/db?ref=v1"
}
inputs = {
  name = local.table
}
