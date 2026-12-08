# The unit is generated at .terragrunt-stack/x/app, so its "../../../mod" is live/mod, not the
# catalog's sibling stack13/mod. The nested stack's "../../units/leaf" resolves from
# .terragrunt-stack/env, where nothing exists.
unit "app" {
  source = "../catalog/units/app"
  path   = "x/app"
}
stack "env" {
  source = "../catalog/stacks/env"
  path   = "env"
}
