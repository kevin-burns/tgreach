variable "cidr" {}
variable "tags" {
  type    = map(string)
  default = {}
}
resource "aws_vpc" "this" {
  cidr_block = var.cidr
  tags       = var.tags
}
output "id" { value = aws_vpc.this.id }
output "cidr_block" { value = aws_vpc.this.cidr_block }
