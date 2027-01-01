variable "npm_token" {
  type      = string
  sensitive = true
  ephemeral = true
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
  organization        = "default"
  name                = "npm-proxy"
  format              = "npm"
  type                = "proxy"
  blob_store          = "main"
  remote_url          = "https://registry.npmjs.org"
  cleanup_unused_days = 90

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
