terraform {
  source = "../../mod"
}
include "c" {
  path = "../gen-noifexists.hcl"
}
