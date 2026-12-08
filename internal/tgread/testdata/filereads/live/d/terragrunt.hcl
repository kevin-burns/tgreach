terraform {
  source = "../../mods/plain"
  extra_arguments "vars" {
    commands  = ["plan", "apply"]
    arguments = ["-var", "in=one"]
  }
}
