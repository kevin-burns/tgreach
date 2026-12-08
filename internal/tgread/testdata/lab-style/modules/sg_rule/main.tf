variable "sg_id" {}
variable "cidr" {}
resource "aws_vpc_security_group_ingress_rule" "this" {
  security_group_id = var.sg_id
  cidr_ipv4         = var.cidr
  from_port         = 443
  to_port           = 443
  ip_protocol       = "tcp"
}
