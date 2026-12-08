terraform {
  source = "../../mod"
}
include "c" {
  path   = "../common-dep.hcl"
  expose = true
}
inputs = { in = include.c.dependency.u.outputs.id }
