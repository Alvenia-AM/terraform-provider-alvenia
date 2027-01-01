resource "alvenia_organization_member" "ci" {
  organization = "default"
  username     = "ci"
  role         = "member"
}

resource "alvenia_repository_permission" "ci" {
  organization = "default"
  repository   = "npm-hosted"
  username     = alvenia_organization_member.ci.username
  permission   = "write"
}
