include "x" {
  path = "${get_env("WHERE", ".")}/x.hcl"
}
terraform {
  source = "../../../modules//vpc"
}
