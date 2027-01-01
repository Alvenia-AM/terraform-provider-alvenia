// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// apiResource is what every resource holds: the client the provider configured.
type apiResource struct {
	api *client.ClientWithResponses
}

func (r *apiResource) Configure(
	_ context.Context,
	req resource.ConfigureRequest,
	_ *resource.ConfigureResponse,
) {
	// Nil while Terraform validates a configuration, before it configures the provider.
	r.api, _ = req.ProviderData.(*client.ClientWithResponses)
}

// apiDataSource is what every data source holds: the client the provider configured.
type apiDataSource struct {
	api *client.ClientWithResponses
}

func (d *apiDataSource) Configure(
	_ context.Context,
	req datasource.ConfigureRequest,
	_ *datasource.ConfigureResponse,
) {
	d.api, _ = req.ProviderData.(*client.ClientWithResponses)
}

// response is what every generated response of the client has.
type response interface {
	StatusCode() int
	ContentType() string
	GetBody() []byte
}

// answered reports whether the API answered a call as expected: with the status want and, unless it is 204, a JSON body.
// Otherwise it adds to diags why action failed.
func answered(
	diags *diag.Diagnostics,
	action string,
	r response,
	err error,
	want int,
) bool {
	summary := "Cannot " + action
	if err != nil {
		diags.AddError(summary, err.Error())
		return false
	}
	if r.StatusCode() != want {
		diags.AddError(summary, refusal(r))
		return false
	}
	// The client decodes a JSON body only: a page of a reverse proxy would leave nothing to read.
	if want != http.StatusNoContent && !strings.Contains(r.ContentType(), "json") {
		diags.AddError(summary, fmt.Sprintf("The server answered %q where the Alvenia API answers JSON: check the provider's url.", r.ContentType()))
		return false
	}
	return true
}

// gone reports whether the API answered that what was asked for does not exist.
func gone(
	r response,
	err error,
) bool {
	return err == nil && r.StatusCode() == http.StatusNotFound
}

// refusal says why the API refused a request, and what its status may hide.
func refusal(
	r response,
) string {
	var p client.Problem
	reason := fmt.Sprintf("The server answered %d %s.", r.StatusCode(), http.StatusText(r.StatusCode()))
	if json.Unmarshal(r.GetBody(), &p) == nil && p.Detail != nil {
		// Below the reason, the server quotes the refused value, which may be a password: it must not reach the logs.
		detail, _, _ := strings.Cut(*p.Detail, "\n")
		reason = fmt.Sprintf("%s (%d)", detail, r.StatusCode())
	}
	switch r.StatusCode() {
	case http.StatusForbidden:
		reason += "\n\nUsers and root organizations are managed by the platform administrator signed in with a username and a password: a token never carries that right. A sub-organization is deleted by an administrator of the one above it."
	case http.StatusNotFound:
		reason += "\n\nAlvenia also answers this for an organization the credentials do not administer."
	}
	return reason
}

// importParts sets the attributes listed in names from an import identifier, which holds their values joined by slashes.
func importParts(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
	names ...string,
) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != len(names) || slices.Contains(parts, "") {
		resp.Diagnostics.AddError("Invalid import identifier", fmt.Sprintf("Expected %s, not %q.", strings.Join(names, "/"), req.ID))
		return
	}
	for i, name := range names {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), parts[i])...)
	}
}

// importID is the identifier importParts reads.
func importID(
	parts ...types.String,
) string {
	values := make([]string, len(parts))
	for i, part := range parts {
		values[i] = part.ValueString()
	}
	return strings.Join(values, "/")
}

// refuseUnsentSecret adds to diags the version of a secret that changes without the secret: the state would record as
// sent what was not.
func refuseUnsentSecret(
	diags *diag.Diagnostics,
	at path.Path,
	secret types.String,
	planned types.Int64,
	current types.Int64,
) {
	if secret.IsNull() && !planned.IsNull() && !planned.Equal(current) {
		diags.AddAttributeError(at, "Missing secret", "Its version changes, which sends it: set it too.")
	}
}
