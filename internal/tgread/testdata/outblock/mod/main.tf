variable "vpc_id" {
  type    = string
  default = ""
}
variable "subnet_ids" {
  type    = list(string)
  default = []
}
resource "terraform_data" "vpc" {
  input = "vpc"
}
resource "terraform_data" "uses_vpc" {
  input = var.vpc_id
}
resource "terraform_data" "uses_subnets" {
  input = var.subnet_ids
}
output "vpc_id" {
  value = terraform_data.vpc.output
}
output "subnet_ids" {
  value = [terraform_data.vpc.output]
}
