locals {
  name = "svc"
}
unit "db" {
  source = "github.com/acme/catalog//units/db?ref=v1"
  path   = "db"
  values = {
    name = "${local.name}-db"
  }
}
unit "app" {
  source = "git::https://github.com/acme/catalog.git//units/app?ref=v1"
  path   = "service/app"
  values = {
    version = "v1"
    name    = local.name
  }
  autoinclude {
    dependency "db" {
      config_path = unit.db.path
      mock_outputs = { arn = "arn:mock" }
    }
    inputs = {
      name      = values.name
      table_arn = dependency.db.outputs.arn
    }
  }
}
