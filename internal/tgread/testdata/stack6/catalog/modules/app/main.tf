variable "name" {}
variable "table_arn" {}
resource "aws_lambda_function" "this" {
  function_name = var.name
  environment { variables = { TABLE = var.table_arn } }
}
