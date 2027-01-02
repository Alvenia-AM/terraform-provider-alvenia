// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccCluster(t *testing.T) {
	name, api := unique(), record(t)
	authority, _ := clientCertificate(t, "authority")
	config := func(settings string) string {
		return fmt.Sprintf(`
provider "alvenia" {
  url = %q
}

resource "alvenia_cluster" "test" {
  organization = "default"
  name         = %q
  %s
}

data "alvenia_cluster" "test" {
  organization = alvenia_cluster.test.organization
  name         = alvenia_cluster.test.name
}
`, api.URL, name, settings)
	}
	const address, read = "alvenia_cluster.test", "data.alvenia_cluster.test"
	const first, renewed = "first-cluster-token", "second-cluster-token"
	const url, moved = `api_url = "https://cluster.example.org:6443"`, `api_url = "https://moved.example.org:6443"`
	trusting := "\n  ca_certificate = <<-EOT\n" + authority + "EOT\n"
	acceptance(
		t,
		refused(config(url), "Missing secret"),
		refused(config(`api_url = "http://cluster.example.org"`+"\ntoken_wo = \""+first+"\""), "Cannot declare the cluster"),
		resource.TestStep{
			Config: config(url + trusting + "token_wo = \"" + first + "\"\ntoken_wo_version = 1"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "api_url", "https://cluster.example.org:6443"),
				resource.TestCheckResourceAttr(read, "ca_certificate", authority),
				resource.TestCheckResourceAttr(read, "images", "0"),
				resource.TestCheckNoResourceAttr(read, "scanned_at"),
				api.last(first, true),
				absentFromState(first),
			),
		},
		resource.TestStep{
			ResourceName:                         address,
			ImportState:                          true,
			ImportStateId:                        "default/" + name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "name",
			ImportStateVerifyIgnore:              []string{"token_wo_version"},
		},
		// Another token under the same version is not sent, and the certificate that stays is: the server replaces it.
		resource.TestStep{
			Config: config(moved + trusting + "token_wo = \"" + renewed + "\"\ntoken_wo_version = 1"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "api_url", "https://moved.example.org:6443"),
				resource.TestCheckResourceAttr(read, "ca_certificate", authority),
				api.last("token", false),
			),
		},
		refused(config(moved+"\ntoken_wo_version = 2"), "Missing secret"),
		// The certificate left out goes away, and the new token is sent.
		resource.TestStep{
			Config: config(moved + "\ntoken_wo = \"" + renewed + "\"\ntoken_wo_version = 2"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(read, "ca_certificate"),
				api.last(renewed, true),
				absentFromState(renewed),
			),
		},
		unchanged(config(moved+"\ntoken_wo = \""+renewed+"\"\ntoken_wo_version = 2")),
		// Deleted outside Terraform, it is planned again.
		resource.TestStep{
			PreConfig: func() {
				deleted, err := admin(t).DeleteClusterWithResponse(t.Context(), "default", name)
				done(t, "delete the cluster", deleted, err, http.StatusNoContent)
			},
			Config: config(moved + "\ntoken_wo = \"" + renewed + "\"\ntoken_wo_version = 2"),
			Check:  resource.TestCheckResourceAttr(address, "name", name),
		},
	)
}
