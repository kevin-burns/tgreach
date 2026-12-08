terraform {
  source = "../../mod"
}
inputs = { in = get_env("GS_LINT_FIXTURE_UNSET") }
