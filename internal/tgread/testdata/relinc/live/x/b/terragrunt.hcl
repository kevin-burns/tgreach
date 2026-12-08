include "root" {
  path = find_in_parent_folders("root.hcl")
}
include "env" {
  path = find_in_parent_folders("env.hcl")
}
# Several includes: the label says which one to measure from.
terraform {
  source = "${path_relative_from_include("root")}/mods//${path_relative_to_include("root")}"
}
inputs = {
  name = replace(path_relative_to_include("root"), "/", "-")
}
