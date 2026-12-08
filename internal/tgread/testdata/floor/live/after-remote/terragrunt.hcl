terraform { source = "../../mod" }
dependency "r" {
  config_path  = "../remote-near"
  mock_outputs = { id = "m" }
}
inputs = { x = dependency.r.outputs.id }
