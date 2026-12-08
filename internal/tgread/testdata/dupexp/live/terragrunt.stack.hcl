unit "app" {
  expansion {
    for_each = toset(["a", "b"])
  }
  source = "../catalog/units/app"
  path   = "app"
}
