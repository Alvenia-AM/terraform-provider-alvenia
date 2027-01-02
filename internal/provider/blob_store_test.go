// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccBlobStoreOnTheServersDisks(t *testing.T) {
	name := unique()
	config := func(path string) string {
		return fmt.Sprintf(`
resource "alvenia_blob_store" "test" {
  organization = "default"
  name         = %q
  file         = { path = %q }
}

data "alvenia_blob_store" "test" {
  organization = alvenia_blob_store.test.organization
  name         = alvenia_blob_store.test.name
}
`, name, path)
	}
	served := os.Getenv("ALVENIA_BLOB_ROOT") + "/default/" + name
	acceptance(
		t,
		resource.TestStep{
			Config: config(name),
			Check: resource.ComposeAggregateTestCheckFunc(
				// The path stays as configured, where the server answers the absolute one.
				resource.TestCheckResourceAttr("alvenia_blob_store.test", "file.path", name),
				resource.TestCheckResourceAttr("data.alvenia_blob_store.test", "file.path", served),
				resource.TestCheckNoResourceAttr("data.alvenia_blob_store.test", "s3.bucket"),
				resource.TestCheckResourceAttr("data.alvenia_blob_store.test", "usage.blob_count", "0"),
				resource.TestCheckResourceAttr("data.alvenia_blob_store.test", "usage.size", "0"),
			),
		},
		unchanged(config(name)),
		resource.TestStep{
			ResourceName:                         "alvenia_blob_store.test",
			ImportState:                          true,
			ImportStateId:                        "default/" + name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "name",
			ImportStateVerifyIgnore:              []string{"file.path"},
		},
		// The absolute path of the same directory, as an import reads it, moves nothing.
		resource.TestStep{Config: config(served), Check: resource.TestCheckResourceAttr("alvenia_blob_store.test", "file.path", served)},
		refused(config(name+"-elsewhere"), "Alvenia cannot move a blob store"),
		refused(`resource "alvenia_blob_store" "test" {
  organization = "default"
  name         = "`+name+`"
  s3           = { endpoint = "s3.example.org", bucket = "b" }
}`, "Alvenia cannot move a blob store"),
	)
}

func TestAccBlobStoreInABucket(t *testing.T) {
	name, api := unique(), record(t)
	config := func(s3 string) string {
		return fmt.Sprintf(`
provider "alvenia" {
  url = %q
}

resource "alvenia_blob_store" "test" {
  organization = "default"
  name         = %q
  s3 = {
    %s
  }
}
`, api.URL, name, s3)
	}
	const secret, renewed = "first-secret-key", "second-secret-key"
	acceptance(
		t,
		resource.TestStep{
			Config: config(`endpoint = "s3.example.org", bucket = "artifacts", prefix = "a/", access_key = "key", secret_key_wo = "` + secret + `", secret_key_wo_version = 1, spool_dir = "spool"`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("alvenia_blob_store.test", "s3.insecure", "false"),
				resource.TestCheckResourceAttr("alvenia_blob_store.test", "s3.spool_dir", "spool"),
				api.last(secret, true),
				absentFromState(secret),
			),
		},
		resource.TestStep{
			ResourceName:                         "alvenia_blob_store.test",
			ImportState:                          true,
			ImportStateId:                        "default/" + name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "name",
			ImportStateVerifyIgnore:              []string{"s3.spool_dir", "s3.secret_key_wo_version"},
		},
		// Another secret under the same version is not sent: the version says when it changed.
		resource.TestStep{
			Config: config(`endpoint = "s3.example.org", bucket = "artifacts", prefix = "a/", access_key = "key", secret_key_wo = "` + renewed + `", secret_key_wo_version = 1, region = "gra"`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("alvenia_blob_store.test", "s3.region", "gra"),
				resource.TestCheckNoResourceAttr("alvenia_blob_store.test", "s3.spool_dir"),
				api.last(renewed, false),
			),
		},
		refused(config(`endpoint = "s3.example.org", bucket = "artifacts", prefix = "a/", access_key = "key", secret_key_wo_version = 2`), "Missing secret"),
		resource.TestStep{
			Config: config(`endpoint = "s3.example.org", bucket = "artifacts", prefix = "a/", access_key = "key", secret_key_wo = "` + renewed + `", secret_key_wo_version = 2, insecure = true`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("alvenia_blob_store.test", "s3.insecure", "true"),
				resource.TestCheckNoResourceAttr("alvenia_blob_store.test", "s3.region"),
				api.last(renewed, true),
				absentFromState(renewed),
			),
		},
		refused(config(`endpoint = "s3.example.org", bucket = "other", prefix = "a/"`), "Alvenia cannot move a blob store"),
	)
}

func TestAccBlobStoreIsOnDisksOrInABucket(t *testing.T) {
	acceptance(t, refused(`resource "alvenia_blob_store" "test" {
  organization = "default"
  name         = "both"
  file         = { path = "x" }
  s3           = { endpoint = "s3.example.org", bucket = "b" }
}`, "Invalid Attribute Combination"))
}
