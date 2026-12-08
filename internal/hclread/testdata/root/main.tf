variable "a" {}
variable "names" {}
variable "ports" {}
variable "team" {}
variable "single" {}
locals {
  b = "${var.a}-x"
  c = upper(local.b)
}
provider "aws" {
  default_tags { tags = { team = var.team } }
}
resource "aws_thing" "from_local" { name = local.c }
resource "aws_thing" "unrelated"  { name = "static" }
resource "aws_sg" "dyn" {
  dynamic "ingress" {
    for_each = var.ports
    content { port = ingress.value }
  }
}
resource "aws_thing" "triggered" {
  lifecycle { replace_triggered_by = [aws_thing.from_local] }
}
module "kids" {
  source   = "../child"
  for_each = var.names
  label    = each.value
}
module "single" {
  source = "../child"
  label  = var.single
}
module "remote" {
  source = "terraform-aws-modules/vpc/aws"
  cidr   = var.a
}
resource "aws_thing" "uses_kids"   { ids = [for k, m in module.kids : m.id] }
resource "aws_thing" "uses_remote" { vpc = module.remote.vpc_id }
moved {
  from = aws_thing.old
  to   = aws_thing.from_local
}
removed {
  from = aws_thing.gone
  lifecycle { destroy = false }
}
resource "aws_thing" "after_single" { depends_on = [module.single] }
variable "region_east" {}
provider "aws" {
  alias  = "east"
  region = var.region_east
}
resource "aws_thing" "in_east" { provider = aws.east }
module "ghost" {
  source = "../does-not-exist"
  x      = var.a
}
resource "aws_thing" "uses_ghost" { y = module.ghost.out }
resource "aws_thing" "explicit_prefix" { id = resource.aws_thing.from_local.id }
