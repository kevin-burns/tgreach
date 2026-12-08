variable "r1" {}
variable "r2" {}
provider "aws" { region = var.r1 }
provider "aws" {
  alias  = "remote"
  region = var.r2
}
module "m" {
  source    = "./m"
  providers = { aws = aws.remote }
}
module "n" { source = "./n" }
