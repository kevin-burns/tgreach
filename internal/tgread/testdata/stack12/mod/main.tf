variable "role" {
  type    = string
  default = ""
}
resource "terraform_data" "r" {
  input = var.role
}
output "id" {
  value = terraform_data.r.output
}
