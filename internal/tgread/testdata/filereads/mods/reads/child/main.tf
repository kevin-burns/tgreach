variable "path" {
  type = string
}
variable "dflt" {
  type    = string
  default = "dflt.txt"
}
resource "terraform_data" "c" {
  input = file(var.path)
}
resource "terraform_data" "d" {
  input = file("${path.module}/${var.dflt}")
}
output "zip" {
  value = "${path.module}/out.zip"
}
variable "cpath" {
  type = string
}
resource "terraform_data" "ccond" {
  input = file(var.cpath)
}
variable "cdir" {
  type = string
}
resource "terraform_data" "ct" {
  input = file("${var.cdir}/child.txt")
}
