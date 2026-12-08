# Stack-level autoinclude (Terragrunt docs, hcl/blocks/autoinclude): its unit and stack blocks
# are added to the nested stack, a same-named block replaces the nested one, and expressions
# resolve here, in the declaring stack file.
locals {
  tier = "t9"
}
stack "env" {
  source = "../catalog/stacks/env"
  path   = "env"
  values = { name = "a" }
  autoinclude {
    unit "extra" {
      source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/app"
      path   = "extra-${local.tier}"
      values = { role = "${local.tier}-extra" }
    }
    unit "u" {
      source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/units/app"
      path   = "u2"
      values = { role = "override-${local.tier}" }
    }
    stack "sub" {
      source = "${dirname(find_in_parent_folders("root.hcl"))}/catalog/stacks/leaf"
      path   = "sub"
      values = { name = local.tier }
    }
  }
}
