resource "alvenia_organization" "acme" {
  slug = "acme"
  name = "Acme"
}

# Lets the account the provider signs in with manage what the organization holds.
resource "alvenia_organization_member" "admin" {
  organization = alvenia_organization.acme.slug
  username     = "admin"
  role         = "admin"
}

resource "alvenia_organization" "treasury" {
  depends_on = [alvenia_organization_member.admin]

  slug   = "treasury"
  name   = "Treasury"
  parent = alvenia_organization.acme.slug
}
