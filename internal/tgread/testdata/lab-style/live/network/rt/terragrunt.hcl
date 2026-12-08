include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//route_table"
}
dependency "vpc" {
  config_path  = "../vpc"
  mock_outputs = { id = "vpc-mock", cidr_block = "10.0.0.0/16" }
}
inputs = {
  vpc_id = dependency.vpc.outputs.id
}
