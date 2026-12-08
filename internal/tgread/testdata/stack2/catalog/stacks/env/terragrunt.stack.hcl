unit "db" {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/db"
  path   = "db"
  values = {
    name = "${values.name}-db"
  }
}
