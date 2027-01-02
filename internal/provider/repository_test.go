// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// withStores declares the blob stores name and name-2 before config.
func withStores(
	name string,
	config string,
) string {
	return fmt.Sprintf(`
resource "alvenia_blob_store" "test" {
  organization = "default"
  name         = %[1]q
  file         = { path = %[1]q }
}

resource "alvenia_blob_store" "other" {
  organization = "default"
  name         = "%[1]s-2"
  file         = { path = "%[1]s-2" }
}
`, name) + config
}

func importRepository(
	address string,
	name string,
	ignored ...string,
) resource.TestStep {
	return resource.TestStep{
		ResourceName:                         address,
		ImportState:                          true,
		ImportStateId:                        "default/" + name,
		ImportStateVerify:                    true,
		ImportStateVerifyIdentifierAttribute: "name",
		ImportStateVerifyIgnore:              ignored,
	}
}

func TestAccHostedRepository(t *testing.T) {
	name := unique()
	config := func(store string, settings string) string {
		return withStores(name, fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization = "default"
  name         = %q
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.%s.name
  %s
}

data "alvenia_repository" "test" {
  organization = alvenia_repository.test.organization
  name         = alvenia_repository.test.name
}
`, name, store, settings))
	}
	const address = "alvenia_repository.test"
	acceptance(
		t,
		resource.TestStep{
			Config: config("test", "max_upload_bytes = 1000000\nanonymous_read = true"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "url", "/repository/default/"+name+"/"),
				resource.TestCheckResourceAttr(address, "upload_limit_bytes", "1000000"),
				resource.TestCheckNoResourceAttr(address, "signing_keys.#"),
				resource.TestCheckNoResourceAttr(address, "metadata_max_age_seconds"),
				resource.TestCheckResourceAttr("data.alvenia_repository.test", "max_upload_bytes", "1000000"),
				resource.TestCheckResourceAttr("data.alvenia_repository.test", "anonymous_read", "true"),
				resource.TestCheckNoResourceAttr("data.alvenia_repository.test", "remote_auth_type"),
				resource.TestCheckNoResourceAttr("data.alvenia_repository.test", "remote_certificate.subject"),
				resource.TestCheckResourceAttr("data.alvenia_repository.test", "usage.asset_count", "0"),
			),
		},
		importRepository(address, name),
		// A setting removed from the configuration, and it alone, goes back to its default, on the server too.
		resource.TestStep{
			Config: config("test", "anonymous_read = true"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "max_upload_bytes", "0"),
				resource.TestCheckResourceAttrWith(address, "upload_limit_bytes", func(limit string) error {
					if limit == "0" || limit == "1000000" {
						return fmt.Errorf("the limit is %s, not the default of the format", limit)
					}
					return nil
				}),
				resource.TestCheckResourceAttr("data.alvenia_repository.test", "max_upload_bytes", "0"),
				resource.TestCheckResourceAttr("data.alvenia_repository.test", "anonymous_read", "true"),
			),
		},
		resource.TestStep{
			Config: config("test", ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.alvenia_repository.test", "anonymous_read", "false"),
			),
		},
		unchanged(config("test", "")),
		refused(config("other", ""), "Alvenia cannot move a repository to another blob store"),
		// Deleted outside Terraform, it is planned again.
		resource.TestStep{
			PreConfig: func() {
				deleted, err := admin(t).DeleteRepositoryWithResponse(t.Context(), "default", name)
				done(t, "delete the repository", deleted, err, http.StatusNoContent)
			},
			Config: config("test", ""),
			Check:  resource.TestCheckResourceAttr(address, "name", name),
		},
	)
}

func TestAccProxyRepositorySendsItsCredentials(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	name := unique()
	// Made apart from Terraform: a blob store that served files cannot be deleted until the worker purges them.
	var store client.BlobStore
	if err := store.FromFileBlobStore(client.FileBlobStore{Name: name, Type: client.FileBlobStoreTypeFile, Config: client.FileBlobStoreConfig{Path: name}}); err != nil {
		t.Fatal(err)
	}
	made, err := admin(t).CreateBlobStoreWithResponse(t.Context(), "default", store)
	done(t, "create the blob store", made, err, http.StatusCreated)
	var received atomic.Value
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Store(r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, "content")
	}))
	defer remote.Close()
	config := func(settings string) string {
		return fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization   = "default"
  name           = %[1]q
  format         = "raw"
  type           = "proxy"
  blob_store     = %[1]q
  remote_url     = %[2]q
  anonymous_read = true
  %[3]s
}
`, name, remote.URL+"/files/", settings)
	}
	// sends reads a new file through the proxy, and checks the credentials its remote received.
	sends := func(want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			received.Store("nothing")
			got, err := http.Get(server + "/repository/default/" + name + "/" + unique())
			if err != nil {
				return err
			}
			defer func() { _ = got.Body.Close() }()
			if got.StatusCode != http.StatusOK || received.Load() != want {
				return fmt.Errorf("the remote received %q on a %d, want %q", received.Load(), got.StatusCode, want)
			}
			return nil
		}
	}
	const address = "alvenia_repository.test"
	acceptance(
		t,
		resource.TestStep{
			Config: config(`remote_auth = { type = "basic", username = "me", secret_wo = "first", secret_wo_version = 1 }`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "metadata_max_age_seconds", "86400"),
				resource.TestCheckResourceAttr(address, "not_found_cache_seconds", "3600"),
				sends("Basic bWU6Zmlyc3Q="),
			),
		},
		importRepository(address, name, "remote_auth.username", "remote_auth.secret_wo_version"),
		// Under the same version the secret is kept, whatever else changes.
		resource.TestStep{
			Config: config(`not_found_cache_seconds = 0
  remote_auth = { type = "basic", username = "me", secret_wo = "renewed", secret_wo_version = 1 }`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "not_found_cache_seconds", "0"),
				sends("Basic bWU6Zmlyc3Q="),
			),
		},
		resource.TestStep{
			Config: config(`remote_auth = { type = "basic", username = "me", secret_wo = "renewed", secret_wo_version = 2 }`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "not_found_cache_seconds", "3600"),
				sends("Basic bWU6cmVuZXdlZA=="),
				absentFromState("renewed"),
			),
		},
		resource.TestStep{Config: config(`remote_auth = { type = "bearer", secret_wo = "token" }`), Check: sends("Bearer token")},
		resource.TestStep{Config: config(""), Check: sends("")},
		unchanged(config("")),
	)
}

func TestAccGroupRepositoryKeepsTheOrderOfItsMembers(t *testing.T) {
	name := unique()
	config := func(members string) string {
		return withStores(name, fmt.Sprintf(`
resource "alvenia_repository" "a" {
  organization = "default"
  name         = "%[1]s-a"
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
}

resource "alvenia_repository" "b" {
  organization = "default"
  name         = "%[1]s-b"
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
}

resource "alvenia_repository" "test" {
  organization = "default"
  name         = %[1]q
  format       = "raw"
  type         = "group"
  members      = %[2]s
}
`, name, members))
	}
	const address = "alvenia_repository.test"
	const first, second = "alvenia_repository.a.name", "alvenia_repository.b.name"
	acceptance(
		t,
		resource.TestStep{
			Config: config("[" + first + ", " + second + "]"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "members.0", name+"-a"),
				resource.TestCheckResourceAttr(address, "members.1", name+"-b"),
				resource.TestCheckNoResourceAttr(address, "blob_store"),
				resource.TestCheckNoResourceAttr(address, "upload_limit_bytes"),
			),
		},
		importRepository(address, name),
		resource.TestStep{
			Config: config("[" + second + ", " + first + "]"),
			Check:  resource.TestCheckResourceAttr(address, "members.0", name+"-b"),
		},
		importRepository(address, name),
		resource.TestStep{Config: config("[]"), Check: resource.TestCheckResourceAttr(address, "members.#", "0")},
		unchanged(config("[]")),
	)
}

func TestAccRepositoryReportsEveryWrongSettingAtOnce(t *testing.T) {
	acceptance(t, resource.TestStep{
		Config: `resource "alvenia_repository" "test" {
  organization     = "default"
  name             = "refused"
  format           = "raw"
  type             = "group"
  max_upload_bytes = 1
}`,
		// Terraform sorts them by line.
		ExpectError: regexp.MustCompile(`(?s)needs members.*has no max_upload_bytes`),
	})
}

func TestAccRepositoryRefusesTheSettingsOfAnotherType(t *testing.T) {
	config := func(settings string) string {
		return `resource "alvenia_repository" "test" {
  organization = "default"
  name         = "refused"
  ` + settings + `
}`
	}
	for settings, message := range map[string]string{
		`format = "raw", type = "hosted"`:                                                                                        "needs blob_store",
		`format = "raw", type = "proxy", blob_store = "main"`:                                                                    "needs remote_url",
		`format = "raw", type = "group"`:                                                                                         "needs members",
		`format = "raw", type = "group", members = [], cleanup_policies = []`:                                                    "has no cleanup_policies",
		`format = "apt", type = "proxy", blob_store = "m", remote_url = "https://e.org", signing_algorithm = "ed25519"`:          "has no signing_algorithm",
		`format = "apt", type = "hosted", blob_store = "main", signing_algorithm = "ed25519", signing_key_wo = "k"`:              "Invalid Attribute Combination",
		`format = "raw", type = "hosted", blob_store = "main", remote_certificate = { certificate = "c", private_key_wo = "k" }`: "has no remote_certificate",
		`format = "raw", type = "hosted", blob_store = "main", remote_url = "https://example.org"`:                               "has no remote_url",
		`format = "floppy", type = "hosted", blob_store = "main"`:                                                                "Unknown repository format",
		`format = "raw", type = "hosted", blob_store = "no-such-store"`:                                                          "Cannot create the repository",
		`format = "raw", type = "proxy", blob_store = "m", remote_url = "https://e.org", members = []`:                           "has no members",
	} {
		t.Run(message, func(t *testing.T) {
			acceptance(t, refused(config(strings.ReplaceAll(settings, ", ", "\n  ")), message))
		})
	}
}
