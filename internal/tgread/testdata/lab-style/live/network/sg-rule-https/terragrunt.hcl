include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//sg_rule"
}
dependency "vpc" {
  config_path  = "../vpc"
  mock_outputs = { id = "vpc-mock", cidr_block = "10.0.0.0/16" }
}
dependency "sg" {
  config_path  = "../sg-app"
  mock_outputs = { id = "sg-mock" }
}
inputs = {
  sg_id = dependency.sg.outputs.id
  cidr  = dependency.vpc.outputs.cidr_block
}
