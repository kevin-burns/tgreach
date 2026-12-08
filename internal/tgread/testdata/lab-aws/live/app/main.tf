variable "subnet_ids"       { type = map(string) }
variable "sg_id"            { type = string }
variable "instance_profile" { type = string }
variable "instance_type"    { type = string }
data "aws_ami" "base" {
  owners      = ["amazon"]
  most_recent = true
  filter {
    name   = "name"
    values = ["amzn2-ami-hvm-*"]
  }
}
resource "aws_launch_template" "app" {
  name_prefix   = "app-"
  image_id      = data.aws_ami.base.id
  instance_type = var.instance_type
}
resource "aws_instance" "app" {
  for_each               = var.subnet_ids
  subnet_id              = each.value
  vpc_security_group_ids = [var.sg_id]
  iam_instance_profile   = var.instance_profile
  launch_template {
    id      = aws_launch_template.app.id
    version = aws_launch_template.app.latest_version
  }
  lifecycle { replace_triggered_by = [aws_launch_template.app.latest_version] }
}
resource "aws_s3_bucket" "artifacts" { bucket = "lab-artifacts" }   # independent
resource "aws_s3_bucket" "cache" {                                   # linked ONLY via replace_triggered_by
  bucket = "lab-cache"
  lifecycle { replace_triggered_by = [aws_launch_template.app] }
}
