dependency "a" {
  config_path  = "../a"
  mock_outputs = { id = "m" }
}
terraform {
  source = "../../mod"
  extra_arguments "v" {
    commands = ["plan"]
    env_vars = { TF_VAR_x = dependency.a.outputs.id }
  }
}
