data "alvenia_cluster" "production" {
  organization = "default"
  name         = "production"
}

# Warns while the Docker repositories are not cleaned.
check "production_is_scanned" {
  assert {
    condition     = data.alvenia_cluster.production.scan_error == null && data.alvenia_cluster.production.scanned_at != null
    error_message = "Alvenia cannot list the images the production cluster uses."
  }
}
