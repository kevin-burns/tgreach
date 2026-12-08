include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//subnet"
}
dependency "vpc" {
  config_path  = "../vpc"
  mock_outputs = { id = "vpc-mock", cidr_block = "10.0.0.0/16" }
}
inputs = {
  vpc_id = dependency.vpc.outputs.id
  cidr   = "10.10.2.0/24"
}
