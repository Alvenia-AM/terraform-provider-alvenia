// SPDX-License-Identifier: EUPL-1.2

// Package provider configures Alvenia through its REST API.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// apiPath is where the server answers the version of the API its client was generated for.
const apiPath = "/api/v1beta"

// callTimeout bounds a call, so that a server that stopped answering does not hang a run.
const callTimeout = time.Minute

type alvenia struct {
	version string
}

type providerModel struct {
	URL      types.String `tfsdk:"url"`
	Token    types.String `tfsdk:"token"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

// New makes the provider, version being the one of its release.
func New(
	version string,
) func() provider.Provider {
	return func() provider.Provider {
		return &alvenia{version: version}
	}
}

func (p *alvenia) Metadata(
	_ context.Context,
	_ provider.MetadataRequest,
	resp *provider.MetadataResponse,
) {
	resp.TypeName = "alvenia"
	resp.Version = p.version
}

func (p *alvenia) Schema(
	_ context.Context,
	_ provider.SchemaRequest,
	resp *provider.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Configures [Alvenia](https://github.com/Alvenia-AM/alvenia), the European artifact repository manager: blob stores, repositories and their cleanup, users, and what they may reach.",
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The address of the server, such as `https://repo.example.org`. Over plain `http`, the credentials travel in clear. Read from `ALVENIA_URL` when left out.",
			},
			"token": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "A token of an administrator of the organizations to configure. It reaches the organization it was issued for and those below it, and never manages users nor root organizations. Read from `ALVENIA_TOKEN` when neither it nor `username` is set.",
			},
			"username": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The account to sign in with instead of a token; managing users needs the platform administrator's. Read from `ALVENIA_USERNAME` when neither it nor `token` is set.",
			},
			"password": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "The password of `username`. Read from `ALVENIA_PASSWORD` when left out.",
			},
		},
	}
}

func (p *alvenia) Configure(
	ctx context.Context,
	req provider.ConfigureRequest,
	resp *provider.ConfigureResponse,
) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, value := range map[string]types.String{"url": config.URL, "token": config.Token, "username": config.Username, "password": config.Password} {
		if value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Value not known yet", "The provider needs this value to plan; it cannot come from a resource that is still to be created.")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	api, err := newClient(config, os.Getenv, p.version)
	if err != nil {
		resp.Diagnostics.AddError("Invalid provider configuration", err.Error())
		return
	}
	resp.ResourceData = api
	resp.DataSourceData = api
}

// newClient makes the client of the configured server; what the configuration leaves out is read with getenv. A
// credential of the configuration silences those of the environment, but for the password of a configured username.
func newClient(
	config providerModel,
	getenv func(string) string,
	version string,
) (*client.ClientWithResponses, error) {
	address := config.URL.ValueString()
	if address == "" {
		address = getenv("ALVENIA_URL")
	}
	// The refused address is not shown: it may hold a password.
	server, err := url.Parse(address)
	if err != nil || (server.Scheme != "https" && server.Scheme != "http") || server.Host == "" {
		return nil, errors.New("url, or ALVENIA_URL, must be the address of the server, such as https://repo.example.org")
	}
	token, username, password := config.Token.ValueString(), config.Username.ValueString(), config.Password.ValueString()
	if token == "" && username == "" && password == "" {
		token, username = getenv("ALVENIA_TOKEN"), getenv("ALVENIA_USERNAME")
	}
	if password == "" && username != "" {
		password = getenv("ALVENIA_PASSWORD")
	}
	switch {
	case token != "" && username != "":
		return nil, errors.New("set either a token or a username, not both")
	case token == "" && username == "":
		return nil, errors.New("set a token (ALVENIA_TOKEN), or a username and its password (ALVENIA_USERNAME, ALVENIA_PASSWORD)")
	case username != "" && password == "":
		return nil, fmt.Errorf("the username %q needs its password (ALVENIA_PASSWORD)", username)
	}
	return client.NewClientWithResponses(
		strings.TrimRight(address, "/")+apiPath,
		client.WithHTTPClient(&http.Client{Timeout: callTimeout}),
		client.WithRequestEditorFn(func(_ context.Context, r *http.Request) error {
			r.Header.Set("User-Agent", "terraform-provider-alvenia/"+version)
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			} else {
				r.SetBasicAuth(username, password)
			}
			return nil
		}),
	)
}

func (p *alvenia) Resources(
	_ context.Context,
) []func() resource.Resource {
	return []func() resource.Resource{
		newBlobStoreResource,
		newBlobStoreSharingResource,
		newCleanupPolicyResource,
		newClusterResource,
		newOrganizationResource,
		newOrganizationMemberResource,
		newRepositoryResource,
		newRepositoryPermissionResource,
		newUserResource,
	}
}

func (p *alvenia) DataSources(
	_ context.Context,
) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newBlobStoreDataSource,
		newBlobStoreSharingDataSource,
		newCleanupPolicyDataSource,
		newClusterDataSource,
		newOrganizationDataSource,
		newOrganizationMemberDataSource,
		newRepositoryDataSource,
		newRepositoryPermissionDataSource,
		newUserDataSource,
	}
}
