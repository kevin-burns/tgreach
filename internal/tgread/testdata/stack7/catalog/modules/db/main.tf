variable "name" {}
resource "aws_dynamodb_table" "this" { name = var.name }
resource "aws_thing" "constant" { name = "fixed" }
output "arn" { value = aws_dynamodb_table.this.arn }
