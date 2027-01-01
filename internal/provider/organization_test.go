// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// The platform administrator creates the organization without becoming a member: reading it must still find it.
func TestAccRootOrganization(t *testing.T) {
	slug := unique()
	config := func(slug string, settings string) string {
		return fmt.Sprintf(`
resource "alvenia_organization" "test" {
  slug = %q
  %s
}

data "alvenia_organization" "test" {
  slug = alvenia_organization.test.slug
}
`, slug, settings)
	}
	const name = `name = "Acme"`
	acceptance(
		t,
		resource.TestStep{
			Config: config(slug, name),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.alvenia_organization.test", "name", "Acme"),
				resource.TestCheckNoResourceAttr("data.alvenia_organization.test", "parent"),
			),
		},
		unchanged(config(slug, name)),
		resource.TestStep{
			ResourceName:                         "alvenia_organization.test",
			ImportState:                          true,
			ImportStateId:                        slug,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "slug",
		},
		refused(config(slug, `name = "Renamed"`), "Alvenia can neither rename nor move an organization"),
		refused(config(slug, name+"\n  parent = \"default\""), "Alvenia can neither rename nor move an organization"),
		resource.TestStep{
			Config: config(slug+"b", `name = "Renamed"`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("alvenia_organization.test", plancheck.ResourceActionReplace),
			}},
		},
	)
}

// A name the plan does not know is checked once it is, when the change is applied.
func TestAccOrganizationRefusesANameKnownWhenApplied(t *testing.T) {
	slug := unique()
	config := func(name string) string {
		return fmt.Sprintf(`
resource "terraform_data" "name" {
  input = %q
}

resource "alvenia_organization" "test" {
  slug = %q
  name = terraform_data.name.output
}
`, name, slug)
	}
	acceptance(
		t,
		resource.TestStep{Config: config("Acme")},
		refused(config("Renamed"), "Alvenia can neither rename nor move an organization"),
	)
}

// withOrganizationBelow declares a root organization the tested account administers, and another under it.
func withOrganizationBelow(
	slug string,
) string {
	return fmt.Sprintf(`
resource "alvenia_organization" "root" {
  slug = %[1]q
  name = "Acme"
}

resource "alvenia_organization_member" "admin" {
  organization = alvenia_organization.root.slug
  username     = %[2]q
  role         = "admin"
}

resource "alvenia_organization" "below" {
  depends_on = [alvenia_organization_member.admin]

  slug   = "%[1]s-below"
  name   = "Below"
  parent = alvenia_organization.root.slug
}
`, slug, os.Getenv("ALVENIA_USERNAME"))
}

func TestAccOrganizationHoldsWhatItsAdministratorCreates(t *testing.T) {
	slug := unique()
	config := withOrganizationBelow(slug) + `
resource "alvenia_blob_store" "test" {
  organization = alvenia_organization.below.slug
  name         = "main"
  file         = { path = "main" }
}

resource "alvenia_repository" "test" {
  organization = alvenia_organization.below.slug
  name         = "files"
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
}
`
	acceptance(
		t,
		resource.TestStep{Config: config, Check: resource.TestCheckResourceAttr("alvenia_organization.below", "parent", slug)},
		unchanged(config),
	)
}

// Without the right to delete it, the API answers that the organization does not exist: it must not leave the state.
func TestAccOrganizationStaysWhenItsDeletionIsNotAllowed(t *testing.T) {
	slug := unique()
	config := withOrganizationBelow(slug)
	acceptance(
		t,
		resource.TestStep{Config: config},
		resource.TestStep{
			PreConfig: func() {
				removed, err := admin(t).RemoveMemberWithResponse(t.Context(), slug, os.Getenv("ALVENIA_USERNAME"))
				done(t, "remove the administrator", removed, err, http.StatusNoContent)
			},
			Config:      config,
			Destroy:     true,
			ExpectError: wrapped("Cannot delete the organization"),
		},
		// Still managed here: once its administrator is back, nothing is created again but the membership.
		resource.TestStep{
			Config: config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("alvenia_organization.below", plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction("alvenia_organization_member.admin", plancheck.ResourceActionCreate),
			}},
		},
	)
}

func TestAccUnknownOrganizationIsAnError(t *testing.T) {
	acceptance(t, refused(`data "alvenia_organization" "test" {
  slug = "`+unique()+`"
}`, "No such organization"))
}
