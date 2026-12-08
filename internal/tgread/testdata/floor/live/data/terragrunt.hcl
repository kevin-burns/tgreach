terraform { source = "../../mod" }
dependency "a" {
  config_path  = "../a"
  mock_outputs = { id = "m" }
}
inputs = { x = dependency.a.outputs.id }
