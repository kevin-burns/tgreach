unit "l" {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/app"
  path   = "l"
  values = { role = "leaf-${values.name}" }
}
