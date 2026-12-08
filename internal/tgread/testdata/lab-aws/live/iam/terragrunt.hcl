include "root" { path = find_in_parent_folders("root.hcl") }
terraform { source = "../..//live/iam" }
inputs = { app_name = "lab" }
