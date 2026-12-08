include "root" { path = "${get_env("NOPE", "../..")}/root.hcl" }
terraform { source = "../../mod" }
