# Ordering-only coupling: finds the queue by NAME, not through a dependency output.
variable "queue_name" {}
data "aws_sqs_queue" "q" { name = var.queue_name }
resource "aws_ssm_parameter" "this" {
  name  = "/lab/queue-url"
  type  = "String"
  value = data.aws_sqs_queue.q.url
}
