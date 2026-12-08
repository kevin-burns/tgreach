variable "seed" {}
module "single" {
  source = "./m"
  seed   = var.seed
}
module "many" {
  source   = "./m"
  for_each = toset(["a", "b"])
  seed     = var.seed
}
resource "aws_thing" "uses_output"         { v = module.single.id }
resource "aws_thing" "uses_index_attr"     { v = module.many["a"].id }
resource "aws_thing" "uses_whole_instance" { v = module.many["a"] }
resource "aws_thing" "uses_for_whole"      { v = [for k, m in module.many : m.id] }
resource "aws_thing" "uses_whole_single"   { v = module.single }
