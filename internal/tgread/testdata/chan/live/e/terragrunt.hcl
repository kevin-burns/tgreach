dependency "a" {
  config_path  = "../a"
  mock_outputs = { id = "m" }
}
terraform {
  source = "../../mod"
  extra_arguments "v" {
    commands  = ["plan"]
    arguments = ["-var", "x=${dependency.a.outputs.id}"]
  }
}
