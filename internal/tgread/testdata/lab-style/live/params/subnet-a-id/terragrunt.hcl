include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//ssm"
}
dependency "subnet" {
  config_path  = "../../network/subnet-a"
  mock_outputs = { id = "subnet-mock" }
}
inputs = {
  name  = "/lab/subnet-a-id"
  value = dependency.subnet.outputs.id
}
