# Shared configuration for every unit below (Terragrunt docs: one root.hcl at the top).
# The source is built per unit from both include-relative paths (the documented example for
# path_relative_from_include): live/a -> ../../mods//live/a.
terraform {
  source = "${path_relative_from_include()}/mods//${path_relative_to_include()}"
}
# Seen on first contact with a public estate: the provider file is looked up above the unit,
# with a fallback relative to the include.
generate "provider" {
  path      = "provider.tf"
  if_exists = "overwrite"
  contents  = file(find_in_parent_folders("provider.block", "${path_relative_from_include()}/provider.block"))
}
