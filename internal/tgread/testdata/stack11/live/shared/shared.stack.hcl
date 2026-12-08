unit "a" {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/a"
  path   = "a"
  values = { x = local.env }
}
