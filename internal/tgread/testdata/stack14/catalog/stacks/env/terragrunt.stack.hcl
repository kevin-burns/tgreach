unit "u" {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/app"
  path   = "u"
  values = { role = "nested-${values.name}" }
}
unit "keep" {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/app"
  path   = "keep"
  values = { role = "keep-${values.name}" }
}
