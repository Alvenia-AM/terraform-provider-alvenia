// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	permissionRepositoryText = "The name of the repository."
	permissionText           = "`read`, or `write` to publish too."
)

type repositoryPermissionModel struct {
	Organization types.String `tfsdk:"organization"`
	Repository   types.String `tfsdk:"repository"`
	Username     types.String `tfsdk:"username"`
	Permission   types.String `tfsdk:"permission"`
}

func (m *repositoryPermissionModel) get(
	ctx context.Context,
	api *client.ClientWithResponses,
) (*client.GetPermissionResponse, error) {
	return api.GetPermissionWithResponse(ctx, m.Organization.ValueString(), m.Repository.ValueString(), m.Username.ValueString())
}

func (m *repositoryPermissionModel) fill(
	p client.UserPermission,
) {
	m.Permission = types.StringValue(string(p.Permission))
}

type repositoryPermissionResource struct {
	apiResource
}

var _ resource.ResourceWithImportState = &repositoryPermissionResource{}

func newRepositoryPermissionResource() resource.Resource {
	return &repositoryPermissionResource{}
}

func (r *repositoryPermissionResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_repository_permission"
}

func (r *repositoryPermissionResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Gives a member of an organization a permission on one of its repositories. The user must already be a member: set `username` from the `alvenia_organization_member`, so that it is created first.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationText,
				PlanModifiers:       replace,
			},
			"repository": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: permissionRepositoryText,
				PlanModifiers:       replace,
			},
			"username": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: usernameText,
				PlanModifiers:       replace,
			},
			"permission": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: permissionText,
				Validators:          []validator.String{stringvalidator.OneOf(string(client.Read), string(client.Write))},
			},
		},
	}
}

func (r *repositoryPermissionResource) grant(
	ctx context.Context,
	diags *diag.Diagnostics,
	m repositoryPermissionModel,
) bool {
	granted, err := r.api.GrantPermissionWithResponse(
		ctx,
		m.Organization.ValueString(),
		m.Repository.ValueString(),
		m.Username.ValueString(),
		client.PermissionGrant{Permission: client.Permission(m.Permission.ValueString())},
	)
	return answered(diags, "grant the permission", granted, err, http.StatusNoContent)
}

// Create refuses a user who already has a permission: the API would replace it without a word. It has no conditional
// creation, so a permission granted between the two calls is still replaced.
func (r *repositoryPermissionResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan repositoryPermissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := plan.get(ctx, r.api)
	if !gone(current, err) {
		if answered(&resp.Diagnostics, "read the permission", current, err, http.StatusOK) {
			resp.Diagnostics.AddError("The user already has a permission", fmt.Sprintf("It is %s. Import it to manage it here, with the identifier %s.", current.JSON200.Permission, importID(plan.Organization, plan.Repository, plan.Username)))
		}
		return
	}
	if !r.grant(ctx, &resp.Diagnostics, plan) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *repositoryPermissionResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state repositoryPermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := state.get(ctx, r.api)
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the permission", got, err, http.StatusOK) {
		return
	}
	state.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *repositoryPermissionResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan repositoryPermissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.grant(ctx, &resp.Diagnostics, plan) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *repositoryPermissionResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state repositoryPermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	revoked, err := r.api.RevokePermissionWithResponse(ctx, state.Organization.ValueString(), state.Repository.ValueString(), state.Username.ValueString())
	if !gone(revoked, err) {
		answered(&resp.Diagnostics, "revoke the permission", revoked, err, http.StatusNoContent)
	}
}

func (r *repositoryPermissionResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "repository", "username")
}

type repositoryPermissionDataSource struct {
	apiDataSource
}

func newRepositoryPermissionDataSource() datasource.DataSource {
	return &repositoryPermissionDataSource{}
}

func (d *repositoryPermissionDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_repository_permission"
}

func (d *repositoryPermissionDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads the permission of a user on a repository.",
		Attributes: map[string]dsschema.Attribute{
			"organization": dsschema.StringAttribute{Required: true, MarkdownDescription: organizationText},
			"repository":   dsschema.StringAttribute{Required: true, MarkdownDescription: permissionRepositoryText},
			"username":     dsschema.StringAttribute{Required: true, MarkdownDescription: usernameText},
			"permission":   dsschema.StringAttribute{Computed: true, MarkdownDescription: permissionText},
		},
	}
}

func (d *repositoryPermissionDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m repositoryPermissionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := m.get(ctx, d.api)
	if !answered(&resp.Diagnostics, "read the permission", got, err, http.StatusOK) {
		return
	}
	m.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
