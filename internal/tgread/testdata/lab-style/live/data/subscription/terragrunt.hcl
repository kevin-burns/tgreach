include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//subscription"
}
dependency "topic" {
  config_path  = "../topic"
  mock_outputs = { arn = "arn:aws:sns:eu-central-1:123456789012:mock" }
}
dependency "queue" {
  config_path  = "../queue"
  mock_outputs = { arn = "arn:aws:sqs:eu-central-1:123456789012:mock", url = "http://mock" }
}
inputs = {
  topic_arn = dependency.topic.outputs.arn
  queue_arn = dependency.queue.outputs.arn
}
