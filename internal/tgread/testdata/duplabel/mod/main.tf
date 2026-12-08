variable "in" {
  type    = string
  default = ""
}
resource "terraform_data" "r" {
  input = var.in
}
output "id" {
  value = terraform_data.r.id
}
