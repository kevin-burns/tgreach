terraform {
  source = "../../../modules//app"
}
dependency "b" {
  config_path = "../broken"
  mock_outputs = { vpc_id = "v" }
}
inputs = { vpc_id = dependency.b.outputs.vpc_id }
