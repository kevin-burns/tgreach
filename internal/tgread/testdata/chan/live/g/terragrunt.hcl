dependency "a" {
  config_path  = "../a"
  mock_outputs = { id = "m" }
}
terraform { source = "../../mod" }
generate "vars" {
  path      = "dep.auto.tfvars"
  if_exists = "overwrite"
  contents  = "x = \"${dependency.a.outputs.id}\"\n"
}
