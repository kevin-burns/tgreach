terraform {
  source = "../../../modules//vpc"
}
dependency "vpc" {
  config_path  = "../vpc"
  mock_outputs = { vpc_id = "v" }
}
generate "cfg" {
  path      = "cfg.tf"
  if_exists = "overwrite"
  contents = <<-EOF
    %{ if dependency.vpc.outputs.vpc_id == "special" }
    resource "aws_thing" "only_sometimes" {}
    %{ endif }
  EOF
}
