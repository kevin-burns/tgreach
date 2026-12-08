dependency "vpc" {
  config_path = "${get_terragrunt_dir()}/vpc"
  mock_outputs = { subnet_ids = ["s"] }
}
