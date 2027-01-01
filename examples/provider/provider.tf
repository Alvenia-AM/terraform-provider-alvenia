terraform {
  required_providers {
    alvenia = {
      source = "alvenia-am/alvenia"
    }
  }
}

# The credentials come from the environment: ALVENIA_TOKEN, or ALVENIA_USERNAME and ALVENIA_PASSWORD.
provider "alvenia" {
  url = "https://repo.example.org"
}
