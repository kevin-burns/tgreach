variable "name" {}
variable "value" {}
resource "aws_ssm_parameter" "this" {
  name  = var.name
  type  = "String"
  value = var.value
}
output "name" { value = aws_ssm_parameter.this.name }
output "arn" { value = aws_ssm_parameter.this.arn }
