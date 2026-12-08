variable "topic_arn" {}
variable "queue_arn" {}
resource "aws_sns_topic_subscription" "this" {
  topic_arn = var.topic_arn
  protocol  = "sqs"
  endpoint  = var.queue_arn
}
