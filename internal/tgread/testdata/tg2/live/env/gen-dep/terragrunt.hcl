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
  contents  = <<-EOF
    resource "aws_ssm_parameter" "cfg" {
      value = ${jsonencode(jsonencode({ vpc = dependency.vpc.outputs.vpc_id }))}
    }
  EOF
}
inputs = { cidr = "10.2.0.0/16" }
