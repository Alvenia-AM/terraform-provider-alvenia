resource "alvenia_organization" "team" {
  slug   = "team"
  name   = "Team"
  parent = "default"
}

resource "alvenia_blob_store_sharing" "main" {
  organization  = "default"
  blob_store    = "main"
  sharing       = "selected"
  organizations = [alvenia_organization.team.slug]
}
