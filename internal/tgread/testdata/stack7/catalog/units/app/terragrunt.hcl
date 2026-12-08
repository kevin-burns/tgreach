include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "github.com/acme/catalog//modules/app?ref=${values.version}"
}
inputs = {
  name      = values.name
  table_arn = "unset"
}
