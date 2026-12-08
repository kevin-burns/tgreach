locals {
  base = { name = "svc" }
}
unit "db" {
  source = "../catalog/units/db"
  path   = "db"
  values = merge(local.base, { extra = "x" })
}
