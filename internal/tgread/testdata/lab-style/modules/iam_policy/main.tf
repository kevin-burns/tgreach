variable "role_name" {}
variable "queue_arn" {}
resource "aws_iam_role_policy" "this" {
  name = "send"
  role = var.role_name
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "sqs:SendMessage", Resource = var.queue_arn }]
  })
}
