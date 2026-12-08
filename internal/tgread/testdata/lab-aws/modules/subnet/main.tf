variable "vpc_id" { type = string }
variable "cidr"   { type = string }
variable "name"   { type = string }
resource "aws_subnet" "this" {
  vpc_id     = var.vpc_id
  cidr_block = var.cidr
  tags       = { Name = var.name }
}
resource "aws_route_table" "this" { vpc_id = var.vpc_id }
resource "aws_route_table_association" "this" {
  subnet_id      = aws_subnet.this.id
  route_table_id = aws_route_table.this.id
}
output "id" { value = aws_subnet.this.id }
