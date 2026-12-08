locals {
  roles = ["web", "api"]
  tier  = "t1"
}
unit "app" {
  expansion {
    for_each = toset(local.roles)
  }
  source = "../catalog/units/app"
  path   = "app/${each.key}"
  values = { role = "${local.tier}-${each.key}" }
}
unit "shard" {
  expansion {
    count = 2
  }
  enabled = count.index != 1
  source  = "../catalog/units/app"
  path    = "shard/${count.index}"
  values  = { role = "shard" }
}
unit "consumer" {
  source = "../catalog/units/consumer"
  path   = "consumer"
  autoinclude {
    dependency "web" {
      config_path  = unit.app["web"].path
      mock_outputs = { id = "mock" }
    }
    inputs = { role = dependency.web.outputs.id }
  }
}
stack "env" {
  expansion {
    for_each = toset(["a", "b"])
  }
  source = "../catalog/stacks/env"
  path   = "env/${each.key}"
  values = { name = each.key }
}
unit "agg" {
  source = "../catalog/units/agg"
  path   = "agg"
  autoinclude {
    dependency "env" {
      config_path  = stack.env["a"].path
      mock_outputs = { u = { x = { id = "mock" } } }
    }
    inputs = { role = dependency.env.outputs.u["x"].id }
  }
}
