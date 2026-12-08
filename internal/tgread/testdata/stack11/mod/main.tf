variable "x" {}
resource "terraform_data" "r" { input = var.x }
