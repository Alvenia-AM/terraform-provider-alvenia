// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestTheProviderPicksItsServerAndCredentials(t *testing.T) {
	text := types.StringValue
	for name, c := range map[string]struct {
		config  providerModel
		env     map[string]string
		wantErr string
		auth    string
	}{
		"token of the configuration": {config: providerModel{Token: text("alv_a")}, auth: "Bearer alv_a"},
		"token of the environment":   {env: map[string]string{"ALVENIA_TOKEN": "alv_b"}, auth: "Bearer alv_b"},
		"a configured token silences the account of the environment": {
			config: providerModel{Token: text("alv_a")},
			env:    map[string]string{"ALVENIA_USERNAME": "admin", "ALVENIA_PASSWORD": "secret"},
			auth:   "Bearer alv_a",
		},
		"a configured account silences the token of the environment": {
			config: providerModel{Username: text("admin"), Password: text("secret")},
			env:    map[string]string{"ALVENIA_TOKEN": "alv_b"},
			auth:   "Basic YWRtaW46c2VjcmV0",
		},
		"account of the environment": {env: map[string]string{"ALVENIA_USERNAME": "admin", "ALVENIA_PASSWORD": "secret"}, auth: "Basic YWRtaW46c2VjcmV0"},
		"no credentials":             {wantErr: "set a token"},
		"both":                       {config: providerModel{Token: text("alv_a"), Username: text("admin")}, wantErr: "not both"},
		"no password":                {config: providerModel{Username: text("admin")}, wantErr: "needs its password"},
		"a configured password is not the one of the account of the environment": {
			config:  providerModel{Password: text("secret")},
			env:     map[string]string{"ALVENIA_USERNAME": "admin", "ALVENIA_TOKEN": "alv_b"},
			wantErr: "set a token",
		},
		"no HTTP address, its password kept out of the message": {config: providerModel{URL: text("ftp://me:hunter2@repo.example.org"), Token: text("alv_a")}, wantErr: "must be the address"},
	} {
		t.Run(name, func(t *testing.T) {
			var got *http.Request
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r }))
			defer server.Close()
			if c.config.URL.IsNull() {
				// A trailing slash, as people paste it.
				c.config.URL = text(server.URL + "/")
			}
			api, err := newClient(c.config, func(key string) string { return c.env[key] }, "1.2.3")
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) || strings.Contains(err.Error(), "hunter2") {
					t.Fatalf("error = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := api.GetUserWithResponse(t.Context(), "jane"); err != nil {
				t.Fatal(err)
			}
			if got.URL.Path != "/api/v1beta/users/jane" || got.Header.Get("Authorization") != c.auth || got.UserAgent() != "terraform-provider-alvenia/1.2.3" {
				t.Errorf("request = %s %q %q", got.URL.Path, got.Header.Get("Authorization"), got.UserAgent())
			}
		})
	}
}

func TestPathsOfABlobStoreAreComparedAsTheServerWritesThem(t *testing.T) {
	for name, c := range map[string]struct {
		a, b string
		want bool
	}{
		"relative and served":                   {"main", "/data/blobs/acme/main", true},
		"served and relative":                   {"/data/blobs/acme/main", "./main/", true},
		"absolute, written otherwise":           {"/data/blobs/acme//main/", "/data/blobs/acme/main", true},
		"another directory":                     {"other", "/data/blobs/acme/main", false},
		"the directory of a longer name":        {"main", "/data/blobs/acme/domain", false},
		"the directory of another organization": {"main", "/data/blobs/other/main", false},
		"two relative paths":                    {"main", "other", false},
		"a relative path leaving the folder":    {"../main", "/data/blobs/acme/main", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := samePath("acme", c.a, c.b); got != c.want {
				t.Errorf("samePath(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
			}
		})
	}
}

// readingAUser is what the provider says of a server answering body.
func readingAUser(
	t *testing.T,
	status int,
	contentType string,
	body string,
) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	api, err := newClient(providerModel{URL: types.StringValue(server.URL), Token: types.StringValue("alv_a")}, func(string) string { return "" }, "test")
	if err != nil {
		t.Fatal(err)
	}
	got, err := api.GetUserWithResponse(t.Context(), "jane")
	var diags diag.Diagnostics
	answered(&diags, "read the user", got, err, http.StatusOK)
	return errorsOf(diags)
}

func TestARefusalNeverShowsTheRefusedValue(t *testing.T) {
	said := readingAUser(t, http.StatusBadRequest, "application/problem+json", `{"detail": "Error at \"/password\": minimum string length is 12\nSchema:\n  {}\n\nValue:\n  \"hunter2\"\n"}`)
	if !strings.Contains(said, "minimum string length is 12 (400)") || strings.Contains(said, "hunter2") {
		t.Errorf("refusal = %q", said)
	}
}

func TestAnAnswerThatIsNotTheAPIIsAnError(t *testing.T) {
	if said := readingAUser(t, http.StatusOK, "text/html", "<html>Sign in</html>"); !strings.Contains(said, "check the provider's url") {
		t.Errorf("answered accepted a page: %q", said)
	}
}
