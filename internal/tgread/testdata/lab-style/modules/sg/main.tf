variable "vpc_id" {}
variable "name" {}
resource "aws_security_group" "this" {
  name   = var.name
  vpc_id = var.vpc_id
}
output "id" { value = aws_security_group.this.id }
