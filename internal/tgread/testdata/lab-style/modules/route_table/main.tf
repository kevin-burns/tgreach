variable "vpc_id" {}
resource "aws_route_table" "this" { vpc_id = var.vpc_id }
output "id" { value = aws_route_table.this.id }
