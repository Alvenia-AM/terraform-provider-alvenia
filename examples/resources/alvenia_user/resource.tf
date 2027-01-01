variable "ci_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "alvenia_user" "ci" {
  username            = "ci"
  password_wo         = var.ci_password
  password_wo_version = 1
}
