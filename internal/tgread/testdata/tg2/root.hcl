locals {
  env_vars = read_terragrunt_config(find_in_parent_folders("env.hcl"))
  env      = local.env_vars.locals.env
  modules_dir = "${get_parent_terragrunt_dir()}/modules"
}
generate "from_file" {
  path      = "from_file.tf"
  if_exists = "overwrite"
  contents  = file("./common/extra.tf")
}
inputs = {
  vpc_id = "static-from-root"
}
