terraform {
  source = "../../../modules//vpc"
}
generate "extra" {
  path      = "extra.tf"
  if_exists = "overwrite"
  # run_cmd output can be any text, so the generated file cannot be read: unreadable.
  contents = "resource \"aws_thing\" \"x\" { name = \"${run_cmd("echo", "x")}\" }"
}
