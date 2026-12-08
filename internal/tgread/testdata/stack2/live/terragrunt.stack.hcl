locals {
  name = "svc"
}
stack "dev" {
  source = "../catalog/stacks/env"
  path   = "dev"
  values = {
    name = local.name
  }
}
