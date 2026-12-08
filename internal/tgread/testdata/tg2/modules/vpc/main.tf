variable "cidr" {}
resource "aws_vpc" "this" { cidr_block = var.cidr }
resource "aws_subnet" "a" { vpc_id = aws_vpc.this.id }
output "vpc_id" { value = aws_vpc.this.id }
output "subnet_ids" { value = [aws_subnet.a.id] }
