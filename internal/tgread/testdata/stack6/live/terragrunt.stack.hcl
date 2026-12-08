locals {
  secret_path = get_env("DB_PATH", "../net")
}
unit "net" {
  source = "../catalog/units/net"
  path   = "net"
}
unit "app" {
  source = "../catalog/units/app"
  path   = "app"
  values = { db_path = "../net" }
}
unit "app_unknown" {
  source = "../catalog/units/app"
  path   = "app-unknown"
  values = { db_path = local.secret_path }
}
