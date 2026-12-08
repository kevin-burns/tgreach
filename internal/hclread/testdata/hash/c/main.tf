variable "x" {}
resource "aws_thing" "one" { name = var.x }
resource "aws_thing" "two" { name = "changed" }
locals { l = "w" }
