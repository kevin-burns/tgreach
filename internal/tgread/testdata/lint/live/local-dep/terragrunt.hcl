terraform {
  source = "../../mod"
}
dependency "u" {
  config_path  = "../up"
  mock_outputs = { id = "m" }
}
locals {
  v = dependency.u.outputs.id
}
inputs = { in = local.v }
