variable "in" {}
resource "aws_thing" "a" { v = local.from_json }
resource "aws_thing" "b" {}
output "out" { value = aws_thing.a.id }
