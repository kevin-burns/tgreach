terraform {
  source = "../../mods/plain"
}
generate "vars" {
  path      = "gen.auto.tfvars"
  if_exists = "overwrite"
  contents  = file("../cfg/c.tfvars")
}
