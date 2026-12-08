locals {
  inner = read_terragrunt_config("${get_terragrunt_dir()}/inner.hcl")
  name  = local.inner.locals.name
}
