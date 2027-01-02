// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccCleanupPolicy(t *testing.T) {
	name := unique()
	config := func(criteria string) string {
		return fmt.Sprintf(`
resource "alvenia_cleanup_policy" "test" {
  organization = "default"
  name         = %q
  %s
}

data "alvenia_cleanup_policy" "test" {
  organization = alvenia_cleanup_policy.test.organization
  name         = alvenia_cleanup_policy.test.name
}
`, name, criteria)
	}
	const address, read = "alvenia_cleanup_policy.test", "data.alvenia_cleanup_policy.test"
	const every = `format         = "npm"
  unused_days    = 30
  published_days = 60
  release_type   = "prerelease"
  name_pattern   = "^@acme/"
  keep_versions  = 5
  keep_pattern   = "^(latest|prod-.*)$"`
	acceptance(
		t,
		// What a policy must set is the server's rule: its refusal is what is shown.
		refused(config(""), "Cannot create the cleanup policy"),
		refused(config(`keep_pattern = "^latest$"`), "Cannot create the cleanup policy"),
		refused(config(`name_pattern = "("`), "Cannot create the cleanup policy"),
		refused(config(`unused_days = 36501`), "36500"),
		refused(config(`release_type = "beta"`), "Invalid Attribute Value Match"),
		refused(config(`format = "floppy"`), "Unknown repository format"),
		resource.TestStep{
			Config: config(every),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "format", "npm"),
				resource.TestCheckResourceAttr(read, "unused_days", "30"),
				resource.TestCheckResourceAttr(read, "published_days", "60"),
				resource.TestCheckResourceAttr(read, "release_type", "prerelease"),
				resource.TestCheckResourceAttr(read, "name_pattern", "^@acme/"),
				resource.TestCheckResourceAttr(read, "keep_versions", "5"),
				resource.TestCheckResourceAttr(read, "keep_pattern", "^(latest|prod-.*)$"),
			),
		},
		unchanged(config(every)),
		resource.TestStep{
			ResourceName:                         address,
			ImportState:                          true,
			ImportStateId:                        "default/" + name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "name",
		},
		// A criterion removed from the configuration is removed from the policy.
		resource.TestStep{
			Config: config("keep_versions = 3"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "keep_versions", "3"),
				resource.TestCheckNoResourceAttr(read, "format"),
				resource.TestCheckNoResourceAttr(read, "unused_days"),
				resource.TestCheckNoResourceAttr(read, "published_days"),
				resource.TestCheckNoResourceAttr(read, "release_type"),
				resource.TestCheckNoResourceAttr(read, "name_pattern"),
				resource.TestCheckNoResourceAttr(read, "keep_pattern"),
			),
		},
		unchanged(config("keep_versions = 3")),
		// Deleted outside Terraform, it is planned again.
		resource.TestStep{
			PreConfig: func() {
				deleted, err := admin(t).DeleteCleanupPolicyWithResponse(t.Context(), "default", name)
				done(t, "delete the cleanup policy", deleted, err, http.StatusNoContent)
			},
			Config: config("keep_versions = 3"),
			Check:  resource.TestCheckResourceAttr(address, "name", name),
		},
	)
}

func TestAccRepositoryNamesItsCleanupPolicies(t *testing.T) {
	name := unique()
	policies := fmt.Sprintf(`
resource "alvenia_cleanup_policy" "a" {
  organization = "default"
  name         = "%[1]s-a"
  unused_days  = 30
}

resource "alvenia_cleanup_policy" "b" {
  organization  = "default"
  name          = "%[1]s-b"
  format        = "raw"
  keep_versions = 5
}
`, name)
	config := func(policies string, settings string) string {
		return withStores(name, policies+fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization = "default"
  name         = %q
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
  %s
}

data "alvenia_repository" "test" {
  organization = alvenia_repository.test.organization
  name         = alvenia_repository.test.name
}
`, name, settings))
	}
	const address, read = "alvenia_repository.test", "data.alvenia_repository.test"
	// Written in another order than the server's.
	const both = "cleanup_policies = [alvenia_cleanup_policy.b.name, alvenia_cleanup_policy.a.name]"
	acceptance(
		t,
		refused(config(policies, `cleanup_policies = ["no-such-policy"]`), "Cannot create the repository"),
		resource.TestStep{
			Config: config(policies, both),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "cleanup_policies.#", "2"),
				resource.TestCheckTypeSetElemAttr(read, "cleanup_policies.*", name+"-a"),
				resource.TestCheckTypeSetElemAttr(read, "cleanup_policies.*", name+"-b"),
			),
		},
		unchanged(config(policies, both)),
		importRepository(address, name),
		resource.TestStep{
			Config: config(policies, both+"\nanonymous_read = true"),
			Check:  resource.TestCheckResourceAttr(read, "cleanup_policies.#", "2"),
		},
		resource.TestStep{
			Config: config(policies, "cleanup_policies = []"),
			Check:  resource.TestCheckResourceAttr(read, "cleanup_policies.#", "0"),
		},
		unchanged(config(policies, "cleanup_policies = []")),
		resource.TestStep{Config: config(policies, both)},
		// Left out, every policy is detached.
		resource.TestStep{
			Config: config(policies, ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(address, "cleanup_policies.#"),
				resource.TestCheckResourceAttr(read, "cleanup_policies.#", "0"),
			),
		},
		unchanged(config(policies, "")),
	)
}

// The server refuses to delete a policy a repository uses, and Terraform deletes before it updates what depended on it,
// unless told otherwise as documented.
func TestAccCleanupPolicyIsDeletedOnceDetached(t *testing.T) {
	name := unique()
	config := func(policy string, settings string) string {
		return withStores(name, policy+fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization = "default"
  name         = %q
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
  %s
}
`, name, settings))
	}
	acceptance(
		t,
		resource.TestStep{Config: config(fmt.Sprintf(`
resource "alvenia_cleanup_policy" "test" {
  organization = "default"
  name         = %q
  unused_days  = 30

  lifecycle {
    create_before_destroy = true
  }
}
`, name), "cleanup_policies = [alvenia_cleanup_policy.test.name]")},
		resource.TestStep{Config: config("", "")},
	)
}
