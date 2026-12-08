variable "cidr" {}
variable "other" {}
module "net" {
  source  = "example/net/aws"
  version = "1.0.0"
  cidr    = var.cidr
}
module "missing" {
  source = "example/missing/aws"
  x      = var.other
}
resource "aws_thing" "uses_net" { vpc = module.net.vpc_id }
resource "aws_thing" "uses_missing" { y = module.missing.out }
