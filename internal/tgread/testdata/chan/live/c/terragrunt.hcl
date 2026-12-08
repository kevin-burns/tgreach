dependency "a" {
  config_path  = "../a"
  mock_outputs = { id = "m" }
}
terraform { source = "../../mod" }
inputs = { x = "static" }
