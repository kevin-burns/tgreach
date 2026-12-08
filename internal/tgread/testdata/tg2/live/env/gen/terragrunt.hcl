include "root" {
  path = find_in_parent_folders("root.hcl")
}
locals {
  team = "platform"
}
terraform {
  source = "../../../modules//vpc"
}
generate "extra" {
  path      = "extra.tf"
  if_exists = "overwrite"
  contents  = <<-EOF
    resource "aws_thing" "gen" {
      name   = "${local.team}"
      vpc_id = aws_vpc.this.id
    }
  EOF
}
inputs = { cidr = "10.1.0.0/16" }
