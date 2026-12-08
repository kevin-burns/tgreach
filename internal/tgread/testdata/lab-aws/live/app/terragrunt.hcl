include "root" { path = find_in_parent_folders("root.hcl") }
terraform { source = "../..//live/app" }
dependency "network" {
  config_path  = "../network"
  mock_outputs = { subnet_ids = { a = "subnet-mock" }, sg_id = "sg-mock" }
}
dependency "iam" {
  config_path  = "../iam"
  mock_outputs = { instance_profile = "mock" }
}
inputs = {
  subnet_ids       = dependency.network.outputs.subnet_ids
  sg_id            = dependency.network.outputs.sg_id
  instance_profile = dependency.iam.outputs.instance_profile
  instance_type    = "t3.micro"
}
