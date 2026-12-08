locals {
  db_dir = "../db"
  prefix = "p"
}
unit "db" {
  source = "../catalog/units/db"
  path   = "db"
  values = { name = "n" }
}
unit "app" {
  source = "../catalog/units/app2"
  path   = "app"
  values = { db_path = unit.db.path }
}
unit "app_ai" {
  source = "../catalog/units/app"
  path   = "app-ai"
  values = { name = "v", version = "v1" }
  autoinclude {
    dependency "db" {
      config_path  = local.db_dir
      mock_outputs = { arn = "a" }
    }
    inputs = {
      name      = local.prefix
      table_arn = dependency.db.outputs.arn
    }
  }
}
