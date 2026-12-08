include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//ssm_reader"
}
dependency "param" {
  config_path  = "../subnet-a-id"
  mock_outputs = { name = "/lab/mock", arn = "arn:mock" }
}
inputs = {
  source_name = dependency.param.outputs.name
  name        = "/lab/subnet-a-copy"
}
