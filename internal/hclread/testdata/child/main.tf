variable "label" {}
resource "aws_thing" "inner" { name = var.label }
resource "aws_thing" "constant" { name = "fixed" }
output "id" { value = aws_thing.inner.id }
