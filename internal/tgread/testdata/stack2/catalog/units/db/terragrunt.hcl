include "root" {
  path = find_in_parent_folders("root.hcl")
}
locals {
  table = "${values.name}-tbl"
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/modules/db"
}
inputs = {
  name = local.table
}
