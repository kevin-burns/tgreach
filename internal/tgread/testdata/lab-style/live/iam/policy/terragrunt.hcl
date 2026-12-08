include "root" { path = find_in_parent_folders("root.hcl") }
terraform {
  source = "../../../modules//iam_policy"
}
dependency "role" {
  config_path  = "../role"
  mock_outputs = { name = "mock", arn = "arn:mock" }
}
dependency "queue" {
  config_path  = "../../data/queue"
  mock_outputs = { arn = "arn:aws:sqs:eu-central-1:123456789012:mock", url = "http://mock" }
}
inputs = {
  role_name = dependency.role.outputs.name
  queue_arn = dependency.queue.outputs.arn
}
