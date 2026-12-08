variable "vpc" {}
resource "aws_subnet" "this" { vpc_id = var.vpc }
