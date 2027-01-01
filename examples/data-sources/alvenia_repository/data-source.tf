data "alvenia_repository" "npm" {
  organization = "default"
  name         = "npm"
}

output "npm_registry" {
  value = format("https://repo.example.org%s", data.alvenia_repository.npm.url)
}
