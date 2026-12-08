variable "subnets" { type = map(string) }
variable "vpc_cidr" { type = string }
resource "aws_vpc" "main" { cidr_block = var.vpc_cidr }
module "subnet" {
  source   = "../../modules/subnet"
  for_each = var.subnets
  vpc_id   = aws_vpc.main.id
  cidr     = each.value
  name     = each.key
}
resource "aws_security_group" "app" {
  name   = "app"
  vpc_id = aws_vpc.main.id
}
resource "aws_vpc_security_group_ingress_rule" "https" {
  security_group_id = aws_security_group.app.id
  cidr_ipv4         = var.vpc_cidr
  from_port         = 443
  to_port           = 443
  ip_protocol       = "tcp"
}
resource "aws_s3_bucket" "flow_logs" { bucket = "lab-flow-logs" }   # sibling of the subnets
output "vpc_id"     { value = aws_vpc.main.id }
output "subnet_ids" { value = { for k, m in module.subnet : k => m.id } }
output "sg_id"      { value = aws_security_group.app.id }
