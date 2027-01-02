variable "npm_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "alvenia_cleanup_policy" "unused" {
  organization = "default"
  name         = "unused-90-days"
  unused_days  = 90
}

resource "alvenia_repository" "npm_hosted" {
  organization = "default"
  name         = "npm-hosted"
  format       = "npm"
  type         = "hosted"
  blob_store   = "main"

  lifecycle {
    prevent_destroy = true
  }
}

resource "alvenia_repository" "npm_proxy" {
  organization     = "default"
  name             = "npm-proxy"
  format           = "npm"
  type             = "proxy"
  blob_store       = "main"
  remote_url       = "https://registry.npmjs.org"
  cleanup_policies = [alvenia_cleanup_policy.unused.name]

  remote_auth = {
    type              = "bearer"
    secret_wo         = var.npm_token
    secret_wo_version = 1
  }
}

resource "alvenia_repository" "npm" {
  organization = "default"
  name         = "npm"
  format       = "npm"
  type         = "group"

  members = [
    alvenia_repository.npm_hosted.name,
    alvenia_repository.npm_proxy.name,
  ]
}

# Changing signing_key_wo_version generates another key; the replaced one signs on for a month.
resource "alvenia_repository" "debian" {
  organization                = "default"
  name                        = "debian"
  format                      = "apt"
  type                        = "hosted"
  blob_store                  = "main"
  signing_algorithm           = "ed25519"
  signing_key_wo_version      = 1
  signing_key_transition_days = 30
}
