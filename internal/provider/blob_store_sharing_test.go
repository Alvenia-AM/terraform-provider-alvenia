// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"net/http"
	"testing"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccBlobStoreSharing(t *testing.T) {
	slug := unique()
	store := withOrganizationBelow(slug) + `
resource "alvenia_blob_store" "test" {
  depends_on = [alvenia_organization_member.admin]

  organization = alvenia_organization.root.slug
  name         = "main"
  file         = { path = "main" }
}
`
	shared := func(settings string) string {
		return store + `
resource "alvenia_blob_store_sharing" "test" {
  organization = alvenia_blob_store.test.organization
  blob_store   = alvenia_blob_store.test.name
  ` + settings + `
}

data "alvenia_blob_store_sharing" "test" {
  organization = alvenia_blob_store_sharing.test.organization
  blob_store   = alvenia_blob_store_sharing.test.blob_store
}
`
	}
	const address, read = "alvenia_blob_store_sharing.test", "data.alvenia_blob_store_sharing.test"
	const selected = "sharing = \"selected\"\n  organizations = [alvenia_organization.below.slug]"
	// A repository of the organization below storing in the shared blob store.
	const user = `
resource "alvenia_repository" "test" {
  depends_on = [alvenia_blob_store_sharing.test]

  organization = alvenia_organization.below.slug
  name         = "files"
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
}
`
	left := resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(read, "still_used_by.#", "1"),
		resource.TestCheckResourceAttr(read, "still_used_by.0", slug+"-below/files"),
	)
	acceptance(
		t,
		// Whom a sharing names is the server's rule: its refusal is what is shown.
		refused(shared(`sharing = "selected"`), "Cannot share the blob store"),
		refused(shared("sharing = \"all\"\n  organizations = [alvenia_organization.below.slug]"), "Cannot share the blob store"),
		refused(shared(`sharing = "some"`), "Invalid Attribute Value Match"),
		resource.TestStep{
			Config: shared(selected) + user,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "sharing", "selected"),
				resource.TestCheckResourceAttr(read, "organizations.#", "1"),
				resource.TestCheckTypeSetElemAttr(read, "organizations.*", slug+"-below"),
				resource.TestCheckResourceAttr(read, "still_used_by.#", "0"),
			),
		},
		unchanged(shared(selected)+user),
		resource.TestStep{
			ResourceName:                         address,
			ImportState:                          true,
			ImportStateId:                        slug + "/main",
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "blob_store",
		},
		resource.TestStep{
			Config: shared(`sharing = "all"`) + user,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "sharing", "all"),
				resource.TestCheckResourceAttr(read, "organizations.#", "0"),
			),
		},
		// Withdrawn, it leaves the repository working in the blob store, and says so.
		resource.TestStep{Config: shared(`sharing = "none"`) + user, Check: left},
		unchanged(shared(`sharing = "none"`)+user),
		// Set outside Terraform, it is planned again.
		resource.TestStep{
			PreConfig: func() {
				set, err := admin(t).SetBlobStoreSharingWithResponse(t.Context(), slug, "main", client.BlobStoreSharing{Sharing: client.BlobStoreSharingSharingAll})
				done(t, "share the blob store", set, err, http.StatusOK)
			},
			Config: shared(`sharing = "none"`) + user,
			Check:  left,
		},
	)
}

func TestAccBlobStoreSharingRestoresItsOwnerAlone(t *testing.T) {
	slug := unique()
	store := withOrganizationBelow(slug) + `
resource "alvenia_blob_store" "test" {
  depends_on = [alvenia_organization_member.admin]

  organization = alvenia_organization.root.slug
  name         = "main"
  file         = { path = "main" }
}
`
	const sharing = `
resource "alvenia_blob_store_sharing" "test" {
  organization = alvenia_blob_store.test.organization
  blob_store   = alvenia_blob_store.test.name
  sharing      = "all"
}
`
	const read = `
data "alvenia_blob_store_sharing" "test" {
  organization = alvenia_blob_store.test.organization
  blob_store   = alvenia_blob_store.test.name
}
`
	acceptance(
		t,
		resource.TestStep{Config: store + sharing},
		resource.TestStep{Config: store},
		resource.TestStep{Config: store + read, Check: resource.TestCheckResourceAttr("data.alvenia_blob_store_sharing.test", "sharing", "none")},
		// A sharing set elsewhere is not replaced without a word.
		resource.TestStep{
			PreConfig: func() {
				set, err := admin(t).SetBlobStoreSharingWithResponse(t.Context(), slug, "main", client.BlobStoreSharing{Sharing: client.BlobStoreSharingSharingAll})
				done(t, "share the blob store", set, err, http.StatusOK)
			},
			Config:      store + sharing,
			ExpectError: wrapped("The blob store is already shared"),
		},
	)
}
