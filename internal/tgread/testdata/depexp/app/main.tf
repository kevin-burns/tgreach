variable "ids" {}
variable "one" {}
variable "none" {}
resource "terraform_data" "ids" { input = var.ids }
resource "terraform_data" "one" { input = var.one }
resource "terraform_data" "none" { input = var.none }
