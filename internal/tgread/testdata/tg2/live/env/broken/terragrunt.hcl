terraform {
  source = "${get_env("MODULE_ROOT", "../../../modules")}//vpc"
}
