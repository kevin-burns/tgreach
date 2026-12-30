Feature release: units that call registry modules (`tfr://`) can be read without mapping each
module by hand.

- **Registry modules are read from Terragrunt's download.** A unit whose `terraform.source`
  is `tfr://...?version=V` was unreadable unless its module was given with `--source-map`.
  tgreach now reads the copy Terragrunt downloaded into the unit's `.terragrunt-cache`, after
  `terragrunt init` or any run that downloads the source. It reads a copy only when it is a
  git checkout of the module's repository (`terraform-PROVIDER-NAME` under the namespace) at
  the tag `V` or `vV`, and it reads only the files that repository tracks, not the files
  Terragrunt adds. When no copy matches, the unit stays unreadable and the message says why.
- **One `--source-map` key for a registry module.** `tfr:///NS/NAME/PROVIDER` and
  `tfr://registry.terraform.io/NS/NAME/PROVIDER` (or `registry.opentofu.org`) now share the
  key `NS/NAME/PROVIDER`, in any letter case. The key v0.2.0 asked for, with a leading `/`,
  still works. A private registry keeps its host in the key.
- **A version that was not checked is reported.** A `--source-map` directory is read as it
  is, so its version is not known. `stats`, the `affected` and `blast` reports (text and PR
  comment) and `graph --json` say so. In the JSON this is a new field, `units[].source_note`;
  `schema_version` stays 1.
- **Dependencies:** hashicorp/hcl v2.26.0 and zclconf/go-cty v1.20.1.

Checked with Terragrunt 1.2.4 and OpenTofu 1.13.14.
