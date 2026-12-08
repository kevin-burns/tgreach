terraform {
  source = "../../mod"
}
dependency "u" {
  config_path  = "../does-not-exist"
  mock_outputs = { id = "m" }
}
inputs = { in = dependency.u.outputs.id }
