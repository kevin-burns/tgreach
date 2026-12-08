terraform { source = "git::https://example.com/acme/mods.git//x?ref=v1" }
dependency "up" { config_path = "../a" }
