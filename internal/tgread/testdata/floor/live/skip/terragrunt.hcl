terraform { source = "../../mod" }
dependency "a" {
  config_path  = "../a"
  mock_outputs = { id = "m", name = "n" }
  skip_outputs = true
}
inputs = { x = dependency.a.outputs.name }
