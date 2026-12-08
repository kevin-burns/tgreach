include "root" {
  path = find_in_parent_folders("root.hcl")
}
# One include, in the unit's own file: no label needed.
terraform {
  source = "${path_relative_from_include()}/mods//${path_relative_to_include()}"
}
