stack "dev" {
  source                  = "../catalog/stacks/env"
  path                    = "dev"
  no_dot_terragrunt_stack = true
  values                  = { name = "svc" }
}
