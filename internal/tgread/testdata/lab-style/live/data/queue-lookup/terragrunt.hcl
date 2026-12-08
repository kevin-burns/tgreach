include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//queue_lookup"
}
dependencies {
  paths = ["../queue"]
}
inputs = {
  queue_name = "lab-style-orders"
}
