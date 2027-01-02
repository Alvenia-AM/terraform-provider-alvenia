// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// fingerprintOf is the SHA-256 of a PEM certificate, in lowercase hex.
func fingerprintOf(
	certificate string,
) string {
	block, _ := pem.Decode([]byte(certificate))
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])
}

// heredoc writes a text of several lines in a configuration.
func heredoc(
	text string,
) string {
	return "<<-EOT\n" + strings.TrimSuffix(text, "\n") + "\nEOT\n"
}

func TestAccProxyRepositoryPresentsItsCertificate(t *testing.T) {
	name, api := unique(), record(t)
	first, firstKey := clientCertificate(t, "first")
	renewed, renewedKey := clientCertificate(t, "renewed")
	_, strangerKey := clientCertificate(t, "stranger")
	config := func(settings string) string {
		return fmt.Sprintf(`
provider "alvenia" {
  url = %q
}
`, api.URL) + withStores(name, fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization = "default"
  name         = %q
  format       = "raw"
  type         = "proxy"
  blob_store   = alvenia_blob_store.test.name
  remote_url   = "https://files.example.org/"
  %s
}

data "alvenia_repository" "test" {
  organization = alvenia_repository.test.organization
  name         = alvenia_repository.test.name
}
`, name, settings))
	}
	presenting := func(certificate string, key string) string {
		return "remote_certificate = {\ncertificate = " + heredoc(certificate) + "private_key_wo = " + heredoc(key) + "}\n"
	}
	const address, read = "alvenia_repository.test", "data.alvenia_repository.test"
	const private = "PRIVATE KEY"
	acceptance(
		t,
		refused(config(presenting(first, strangerKey)), "Cannot create the repository"),
		resource.TestStep{
			Config: config(presenting(first, firstKey)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "remote_certificate.certificate", first),
				resource.TestCheckResourceAttr(address, "remote_certificate.fingerprint", fingerprintOf(first)),
				resource.TestCheckResourceAttr(read, "remote_certificate.fingerprint", fingerprintOf(first)),
				resource.TestCheckResourceAttr(read, "remote_certificate.subject", "CN=first"),
				resource.TestCheckResourceAttrSet(read, "remote_certificate.not_after"),
				absentFromState(private),
			),
		},
		unchanged(config(presenting(first, firstKey))),
		importRepository(address, name, "remote_certificate.certificate"),
		// Another setting changes: the certificate is kept, not sent again.
		resource.TestStep{
			Config: config("anonymous_read = true\n" + presenting(first, firstKey)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "remote_certificate.fingerprint", fingerprintOf(first)),
				api.last(private, false),
			),
		},
		resource.TestStep{
			Config: config(presenting(renewed, renewedKey)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(read, "remote_certificate.fingerprint", fingerprintOf(renewed)),
				api.last(private, true),
				absentFromState(private),
			),
		},
		// Removed from the configuration, it is removed from the proxy.
		resource.TestStep{
			Config: config(""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(address, "remote_certificate.fingerprint"),
				resource.TestCheckNoResourceAttr(read, "remote_certificate.fingerprint"),
			),
		},
		unchanged(config("")),
	)
}

// signingKey makes an armored OpenPGP private key, and its fingerprint as Alvenia shows it.
func signingKey(
	t *testing.T,
) (armored string, fingerprint string) {
	t.Helper()
	entity, err := openpgp.NewEntity("Test", "", "test@example.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	w, err := armor.Encode(&b, openpgp.PrivateKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := entity.SerializePrivate(w, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String(), strings.ToUpper(hex.EncodeToString(entity.PrimaryKey.Fingerprint))
}

func TestAccRepositorySigningKey(t *testing.T) {
	name := unique()
	provided, fingerprint := signingKey(t)
	config := func(settings string) string {
		return withStores(name, fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization = "default"
  name         = %q
  format       = "apt"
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
	var current string
	// keeps checks that the current key is the one it was, or not.
	keeps := func(want bool) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			got := s.RootModule().Resources[read].Primary.Attributes["signing_keys.0.fingerprint"]
			if got == "" || (got == current) != want {
				return fmt.Errorf("the current key is %q after %q, kept: want %v", got, current, want)
			}
			current = got
			return nil
		}
	}
	const private = "PGP PRIVATE KEY"
	acceptance(
		t,
		resource.TestStep{
			Config: config(`signing_algorithm = "rsa4096"`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "signing_keys.#", "1"),
				resource.TestCheckNoResourceAttr(address, "signing_keys.0.retires_at"),
				keeps(false),
			),
		},
		importRepository(address, name, "signing_algorithm"),
		// Nothing but a new version replaces the key: an algorithm alone would be recorded without being applied.
		refused(config(`signing_algorithm = "ed25519"`), "The algorithm is the one of a new signing key"),
		resource.TestStep{Config: config("anonymous_read = true"), Check: keeps(true)},
		refused(config(`signing_algorithm = "ed25519"`), "The algorithm is the one of a new signing key"),
		// A planned rotation: the replaced key signs on, the new one first.
		resource.TestStep{
			Config: config("signing_algorithm = \"ed25519\"\nsigning_key_wo_version = 1\nsigning_key_transition_days = 30"),
			Check: resource.ComposeAggregateTestCheckFunc(
				keeps(false),
				resource.TestCheckResourceAttr(read, "signing_keys.#", "2"),
				resource.TestCheckNoResourceAttr(read, "signing_keys.0.retires_at"),
				resource.TestCheckResourceAttrSet(read, "signing_keys.1.retires_at"),
			),
		},
		unchanged(config("signing_algorithm = \"ed25519\"\nsigning_key_wo_version = 1\nsigning_key_transition_days = 30")),
		// A provided key, every older one dropped at once.
		resource.TestStep{
			Config: config("signing_key_wo_version = 2\nsigning_key_wo = " + heredoc(provided)),
			Check: resource.ComposeAggregateTestCheckFunc(
				keeps(false),
				resource.TestCheckResourceAttr(read, "signing_keys.#", "1"),
				resource.TestCheckResourceAttr(read, "signing_keys.0.fingerprint", fingerprint),
				absentFromState(private),
			),
		},
		// The version left out replaces nothing.
		resource.TestStep{Config: config(""), Check: keeps(true)},
		unchanged(config("")),
	)
}

func TestAccRepositoryIsCreatedWithItsSigningKey(t *testing.T) {
	name := unique()
	provided, fingerprint := signingKey(t)
	config := func(format string) string {
		return fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization           = "default"
  name                   = %q
  format                 = %q
  type                   = "group"
  members                = []
  signing_key_wo_version = 1
  signing_key_wo         = %s
}
`, name, format, heredoc(provided))
	}
	acceptance(
		t,
		// Which formats sign is the server's rule: its refusal is what is shown.
		refused(config("raw"), "Cannot create the repository"),
		resource.TestStep{
			Config: config("terraform"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("alvenia_repository.test", "signing_keys.#", "1"),
				resource.TestCheckResourceAttr("alvenia_repository.test", "signing_keys.0.fingerprint", fingerprint),
				absentFromState("PGP PRIVATE KEY"),
			),
		},
		unchanged(config("terraform")),
	)
}
