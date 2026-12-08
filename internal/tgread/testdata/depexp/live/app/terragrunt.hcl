terraform { source = "../../app" }
dependency "vpcs" {
  expansion {
    for_each = toset(["a", "b"])
  }
  config_path  = "../vpc-${each.key}"
  mock_outputs = { id = "mock" }
}
dependency "none" {
  expansion {
    for_each = {}
  }
  config_path  = "../nowhere/${each.key}"
  mock_outputs = { id = "mock" }
}
inputs = {
  ids  = [for k, v in dependency.vpcs : v.outputs.id]
  one  = dependency.vpcs["a"].outputs.id
  none = [for k, v in try(dependency.none, {}) : v.outputs.id]
}
