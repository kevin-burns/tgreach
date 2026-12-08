# Terragrunt rejects a dependency in a stack-level autoinclude: a stack has no dependencies.
stack "env" {
  source = "../catalog/stacks/env"
  path   = "env"
  values = { name = "a" }
  autoinclude {
    dependency "x" {
      config_path = "../somewhere"
    }
  }
}
