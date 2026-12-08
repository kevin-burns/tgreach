unit "u" {
  expansion {
    for_each = toset(["x", "y"])
  }
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/app"
  path   = "u/${each.key}"
  values = { role = "${values.name}-${each.key}" }
}
