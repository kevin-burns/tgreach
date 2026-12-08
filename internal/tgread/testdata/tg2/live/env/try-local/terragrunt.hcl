locals {
  vpc_path = get_env("VPC_PATH", "../vpc")
}
terraform {
  source = "../../../modules//app"
}
dependency "vpc" {
  config_path  = try(local.vpc_path, "../vpc")
  mock_outputs = { vpc_id = "v" }
}
inputs = { vpc_id = dependency.vpc.outputs.vpc_id }
