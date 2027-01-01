resource "alvenia_organization_member" "ci" {
  organization = "default"
  username     = "ci"
  role         = "member"
}
