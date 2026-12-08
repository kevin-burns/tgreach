variable "source_name" {}
variable "name" {}
data "aws_ssm_parameter" "src" { name = var.source_name }
resource "aws_ssm_parameter" "this" {
  name  = var.name
  type  = "String"
  value = "copy-of-${data.aws_ssm_parameter.src.value}"
}
