terraform {
  source = "../../mods/plain"
}
locals {
  cfg = yamldecode(file("../cfg/a.yaml"))
}
inputs = { in = local.cfg.name }
