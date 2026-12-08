variable "seed" {}
resource "aws_thing" "main" { name = "x" }
resource "aws_thing" "lock" { scope = aws_thing.main.id }
resource "aws_thing" "other" { name = var.seed }
output "id" { value = aws_thing.main.id }
output "other" { value = aws_thing.other.id }
