// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// signsIn checks whether password opens the account username.
func signsIn(
	t *testing.T,
	username string,
	password string,
	want int,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := signedIn(t, username, password).ListTokensWithResponse(t.Context())
		if err != nil {
			return err
		}
		if got.StatusCode() != want {
			return fmt.Errorf("signing in answered %d, want %d", got.StatusCode(), want)
		}
		return nil
	}
}

func TestAccUser(t *testing.T) {
	name := unique()
	config := func(settings string) string {
		return fmt.Sprintf(`
resource "alvenia_user" "test" {
  username = %q
  %s
}

data "alvenia_user" "test" {
  username = alvenia_user.test.username
}
`, name, settings)
	}
	const address, first, second = "alvenia_user.test", "the-first-password", "the-second-password"
	acceptance(
		t,
		refused(config(""), "An account is created with a password."),
		// The rules of names and passwords are the server's: its refusal is what is shown.
		refused(config(`password_wo = "short"`), "minimum string length is 12 (400)"),
		// Created disabled, in the two calls it takes.
		resource.TestStep{
			Config: config("disabled = true\npassword_wo = \"" + first + "\""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.alvenia_user.test", "disabled", "true"),
				signsIn(t, name, first, http.StatusUnauthorized),
				absentFromState(first),
			),
		},
		resource.TestStep{
			Config: config("password_wo = \"" + first + "\""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "disabled", "false"),
				resource.TestCheckResourceAttr(address, "admin", "false"),
				signsIn(t, name, first, http.StatusOK),
			),
		},
		unchanged(config("password_wo = \""+second+"\"")),
		// Another password under the same version is not sent: the version says when it changed.
		resource.TestStep{
			Config: config("admin = true\npassword_wo = \"" + second + "\""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.alvenia_user.test", "admin", "true"),
				signsIn(t, name, first, http.StatusOK),
			),
		},
		// A new version without the password would be recorded as sent.
		refused(config("password_wo_version = 2"), "Missing secret"),
		resource.TestStep{
			Config: config("password_wo = \"" + second + "\"\npassword_wo_version = 2"),
			Check: resource.ComposeAggregateTestCheckFunc(
				signsIn(t, name, first, http.StatusUnauthorized),
				signsIn(t, name, second, http.StatusOK),
				absentFromState(second),
			),
		},
		resource.TestStep{
			ResourceName:                         address,
			ImportState:                          true,
			ImportStateId:                        name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "username",
			ImportStateVerifyIgnore:              []string{"password_wo_version"},
		},
	)
}

func TestAccMembershipAndPermission(t *testing.T) {
	name := unique()
	config := func(role string, permission string, more string) string {
		return withStores(name, fmt.Sprintf(`
resource "alvenia_repository" "test" {
  organization = "default"
  name         = %[1]q
  format       = "raw"
  type         = "hosted"
  blob_store   = alvenia_blob_store.test.name
}

resource "alvenia_user" "test" {
  username    = %[1]q
  password_wo = "a-long-enough-password"
}

resource "alvenia_organization_member" "test" {
  organization = "default"
  username     = alvenia_user.test.username
  role         = %[2]q
}

resource "alvenia_repository_permission" "test" {
  organization = "default"
  repository   = alvenia_repository.test.name
  username     = alvenia_organization_member.test.username
  permission   = %[3]q
}

data "alvenia_organization_member" "test" {
  organization = "default"
  username     = alvenia_organization_member.test.username
}

data "alvenia_repository_permission" "test" {
  organization = "default"
  repository   = alvenia_repository.test.name
  username     = alvenia_repository_permission.test.username
}
`, name, role, permission)+more)
	}
	acceptance(
		t,
		resource.TestStep{
			Config: config("member", "read", ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.alvenia_organization_member.test", "role", "member"),
				resource.TestCheckResourceAttr("data.alvenia_repository_permission.test", "permission", "read"),
			),
		},
		resource.TestStep{
			ResourceName:                         "alvenia_organization_member.test",
			ImportState:                          true,
			ImportStateId:                        "default/" + name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "username",
		},
		resource.TestStep{
			ResourceName:                         "alvenia_repository_permission.test",
			ImportState:                          true,
			ImportStateId:                        "default/" + name + "/" + name,
			ImportStateVerify:                    true,
			ImportStateVerifyIdentifierAttribute: "username",
		},
		resource.TestStep{
			ResourceName:  "alvenia_repository_permission.test",
			ImportState:   true,
			ImportStateId: "default/" + name,
			ExpectError:   wrapped("Expected organization/repository/username"),
		},
		resource.TestStep{
			Config: config("admin", "write", ""),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.alvenia_organization_member.test", "role", "admin"),
				resource.TestCheckResourceAttr("data.alvenia_repository_permission.test", "permission", "write"),
			),
		},
		// What already exists is imported, never replaced.
		refused(config("admin", "write", `
resource "alvenia_organization_member" "again" {
  organization = "default"
  username     = alvenia_organization_member.test.username
  role         = "member"
}`), "Already a member of the organization"),
		refused(config("admin", "write", `
resource "alvenia_repository_permission" "again" {
  organization = "default"
  repository   = alvenia_repository.test.name
  username     = alvenia_repository_permission.test.username
  permission   = "read"
}`), "The user already has a permission"),
		// A membership withdrawn elsewhere takes the permission with it: both are planned again.
		resource.TestStep{
			PreConfig: func() {
				removed, err := admin(t).RemoveMemberWithResponse(t.Context(), "default", name)
				done(t, "remove the member", removed, err, http.StatusNoContent)
			},
			Config: config("member", "read", ""),
			Check:  resource.TestCheckResourceAttr("data.alvenia_repository_permission.test", "permission", "read"),
		},
	)
}

func TestAccATokenConfiguresAnOrganizationButNoUser(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	name := unique()
	issued, err := admin(t).CreateTokenWithResponse(t.Context(), client.TokenCreate{Name: name, Organization: "default"})
	done(t, "issue a token", issued, err, http.StatusCreated)
	provider := fmt.Sprintf("provider \"alvenia\" {\n  token = %q\n}\n", issued.JSON201.Token)
	acceptance(
		t,
		resource.TestStep{
			Config: provider + withStores(name, ""),
			Check:  resource.TestCheckResourceAttr("alvenia_blob_store.test", "name", name),
		},
		refused(provider+fmt.Sprintf(`resource "alvenia_user" "test" {
  username    = %q
  password_wo = "a-long-enough-password"
}`, name), "a token never carries that right"),
		refused(provider+`data "alvenia_blob_store" "test" {
  organization = "elsewhere"
  name         = "main"
}`, "an organization the credentials do not administer"),
	)
}
