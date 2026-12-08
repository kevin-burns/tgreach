terraform { source = "../../mod" }
dependency "p" {
  config_path  = "../paths"
  mock_outputs = { id = "m" }
}
inputs = { x = dependency.p.outputs.id }
