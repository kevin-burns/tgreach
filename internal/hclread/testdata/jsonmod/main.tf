variable "in" {}
module "child" {
  source = "./child"
  in     = var.in
}
resource "aws_thing" "top" { v = module.child.out }
