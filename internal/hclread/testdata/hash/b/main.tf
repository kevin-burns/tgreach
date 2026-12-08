# a comment and reformatting only
variable "x" {}
resource "aws_thing" "one" {
  name = var.x # same
}
resource "aws_thing" "two" { name = "fixed" }
locals {
  l = "v"
}
