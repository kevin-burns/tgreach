variable "name" {
  type    = string
  default = "app"
}
variable "pfile" {
  type    = string
  default = ""
}
resource "terraform_data" "lit" {
  input = file("${path.module}/files/lit.json")
}
resource "terraform_data" "tmpl" {
  input = templatefile("${path.module}/files/t.tftpl", { n = 1 })
}
resource "terraform_data" "pre" {
  input = file("${path.module}/policies/${var.name}.json")
}
resource "terraform_data" "unk" {
  input = file(var.pfile)
}
resource "terraform_data" "none" {
  input = "x"
}
resource "terraform_data" "mid" {
  input = file("${path.module}/env-${var.name}/policy.json")
}
variable "zip" {
  type    = string
  default = "build/other.zip"
}
data "archive_file" "zip" {
  type        = "zip"
  source_dir  = "${path.module}/lambda"
  output_path = "${path.module}/build/fn.zip"
}
resource "aws_lambda_function" "fn" {
  function_name    = "fn"
  role             = "arn:aws:iam::000000000000:role/fn"
  handler          = "index.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.zip.output_path
  source_code_hash = data.archive_file.zip.output_base64sha256
}
resource "aws_lambda_function" "byvar" {
  function_name = "byvar"
  role          = "arn:aws:iam::000000000000:role/fn"
  handler       = "index.handler"
  runtime       = "python3.12"
  filename      = var.zip
}
resource "aws_s3_object" "obj" {
  bucket = "b"
  key    = "k"
  source = "${path.module}/files/obj.txt"
}
locals {
  ldir  = "${path.module}/files"
  lfile = "${local.ldir}/loc.txt"
  lcond = var.name == "prod" ? "${local.ldir}/prod.json" : "${local.ldir}/dev.json"
}
resource "terraform_data" "bylcond" {
  input = file(local.lcond)
}
resource "terraform_data" "byloc" {
  input = filemd5(local.lfile)
}
module "child" {
  source = "./child"
  path   = "${path.module}/files/child.txt"
  cdir   = "${path.module}/files"
  cpath  = var.name == "prod" ? "${path.module}/files/prod.json" : "${path.module}/files/dev.json"
}
resource "aws_lambda_function" "bymod" {
  function_name = "bymod"
  role          = "arn:aws:iam::000000000000:role/fn"
  handler       = "index.handler"
  runtime       = "python3.12"
  filename      = module.child.zip
}
resource "aws_lambda_function" "fn2" {
  function_name    = "fn2"
  role             = "arn:aws:iam::000000000000:role/fn"
  handler          = "index.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.zip.output_path
  source_code_hash = filebase64sha256(data.archive_file.zip.output_path)
}
data "local_file" "lf" {
  filename = "${path.module}/files/lf.txt"
}
resource "terraform_data" "bycond" {
  input = file(var.name == "prod" ? "${path.module}/files/prod.json" : "${path.module}/files/dev.json")
}
