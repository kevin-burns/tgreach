terraform { source = "../../mod" }
locals { c = read_terragrunt_config("common.hcl") }
inputs = { x = local.c.dependency.a.outputs.name }
