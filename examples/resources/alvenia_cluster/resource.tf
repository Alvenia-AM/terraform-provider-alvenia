variable "cluster_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "alvenia_cluster" "production" {
  organization     = "default"
  name             = "production"
  api_url          = "https://kubernetes.example.org:6443"
  ca_certificate   = file("ca.crt")
  token_wo         = var.cluster_token
  token_wo_version = 1
}
