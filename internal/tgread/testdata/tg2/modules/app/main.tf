variable "vpc_id" {}
variable "subnet_ids" {}
variable "cache_subnets" {}
variable "name" {}
resource "aws_instance" "app" { subnet_id = var.subnet_ids[0] }
resource "aws_security_group" "app" { vpc_id = var.vpc_id }
resource "aws_elasticache_subnet_group" "c" { subnet_ids = var.cache_subnets }
resource "aws_thing" "named" { name = var.name }
