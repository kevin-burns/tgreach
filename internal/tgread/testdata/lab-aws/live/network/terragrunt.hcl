include "root" { path = find_in_parent_folders("root.hcl") }
terraform { source = "../..//live/network" }
inputs = {
  vpc_cidr = "10.0.0.0/16"
  subnets  = { a = "10.0.1.0/24", b = "10.0.2.0/24" }
}
