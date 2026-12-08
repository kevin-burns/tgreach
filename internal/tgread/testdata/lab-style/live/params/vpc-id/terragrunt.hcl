include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//ssm"
  extra_arguments "vpc" {
    commands = ["plan", "apply"]
    env_vars = { TF_VAR_value = dependency.vpc.outputs.id }
  }
}
dependency "vpc" {
  config_path  = "../../network/vpc"
  mock_outputs = { id = "vpc-mock", cidr_block = "10.0.0.0/16" }
}
inputs = {
  name = "/lab/vpc-id"
}
