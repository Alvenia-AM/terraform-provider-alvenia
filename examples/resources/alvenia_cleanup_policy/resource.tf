# Deletes the pre-releases nobody downloaded for three months, but for the five newest of each package.
resource "alvenia_cleanup_policy" "prereleases" {
  organization  = "default"
  name          = "old-prereleases"
  format        = "npm"
  release_type  = "prerelease"
  unused_days   = 90
  keep_versions = 5
}

# Keeps the ten newest tags of each image, plus latest and every production one.
resource "alvenia_cleanup_policy" "images" {
  organization  = "default"
  name          = "images"
  format        = "docker"
  keep_versions = 10
  keep_pattern  = "^(latest|prod-.*)$"

  # Deletes the policy after the repositories that named it are updated, not before.
  lifecycle {
    create_before_destroy = true
  }
}
