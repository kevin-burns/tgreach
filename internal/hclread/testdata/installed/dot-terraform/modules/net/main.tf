variable "cidr" {}
resource "aws_vpc" "this" { cidr_block = var.cidr }
resource "aws_thing" "constant" { name = "static" }
module "sub" {
  source = "example/sub/aws"
  vpc    = aws_vpc.this.id
}
module "loc" {
  source = "./modules/local"
  vpc    = aws_vpc.this.id
}
output "vpc_id" { value = aws_vpc.this.id }
