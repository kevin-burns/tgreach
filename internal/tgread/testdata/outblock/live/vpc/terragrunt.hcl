include "root" {
  path = find_in_parent_folders("root.hcl")
}
terraform {
  source = "${dirname(find_in_parent_folders("root.hcl"))}/mod"
}
locals {
  mock_prefix = "mock"
}
# Experimental (outputs-block): declares the mocks once, for every dependent.
outputs {
  mock_strategy {
    allowed_commands = ["validate", "plan"]
  }
  output "vpc_id" {
    mock_value = "${local.mock_prefix}-vpc"
  }
  output "subnet_ids" {
    mock_value = ["${local.mock_prefix}-subnet"]
  }
}
