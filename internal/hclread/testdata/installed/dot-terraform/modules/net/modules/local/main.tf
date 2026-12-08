variable "vpc" {}
resource "aws_route" "this" { vpc = var.vpc }
