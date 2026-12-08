terraform { source = "../../app" }
dependency "vpcs" {
  expansion {
    for_each = toset(["a", "b"])
  }
  config_path  = "../vpc-${each.key}"
  mock_outputs = { id = "mock" }
}
inputs = {
  ids  = []
  one  = dependency.vpcs["b"].outputs.id
  none = []
}
