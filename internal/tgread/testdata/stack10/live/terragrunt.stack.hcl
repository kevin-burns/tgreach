locals { env = "dev" }
unit "on" {
  source  = "../catalog/units/app"
  path    = "on"
  enabled = true
}
unit "off" {
  source  = "../catalog/units/app"
  path    = "off"
  enabled = local.env != "dev"
}
unit "maybe" {
  source  = "../catalog/units/app"
  path    = "maybe"
  enabled = get_env("GS_TEST_UNSET_FLAG", "") == "1"
}
