variable "s3_secret_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "alvenia_blob_store" "main" {
  organization = "default"
  name         = "main"

  s3 = {
    endpoint              = "s3.gra.io.cloud.ovh.net"
    region                = "gra"
    bucket                = "artifacts"
    access_key            = "0123456789abcdef"
    secret_key_wo         = var.s3_secret_key
    secret_key_wo_version = 1
  }
}

resource "alvenia_blob_store" "disk" {
  organization = "default"
  name         = "disk"

  file = {
    path = "disk"
  }
}
