data "alvenia_repository_permission" "ci" {
  organization = "default"
  repository   = "npm-hosted"
  username     = "ci"
}
