// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"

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
	organizationText = "The slug of the organization."
	roleText         = "`admin` administers the organization and every one below it; `member` reaches the repositories a permission opens."
)

type organizationMemberModel struct {
	Organization types.String `tfsdk:"organization"`
	Username     types.String `tfsdk:"username"`
	Role         types.String `tfsdk:"role"`
}

// readMember looks m up among the members of its organization, the API reading none on its own, and fills its role;
// found is false when it is not one, or when the organization does not exist.
func readMember(
	ctx context.Context,
	api *client.ClientWithResponses,
	diags *diag.Diagnostics,
	m *organizationMemberModel,
) (found bool) {
	got, err := api.ListMembersWithResponse(ctx, m.Organization.ValueString())
	if gone(got, err) || !answered(diags, "read the members of the organization", got, err, http.StatusOK) {
		return false
	}
	i := slices.IndexFunc(*got.JSON200, func(member client.Member) bool {
		return member.Username == m.Username.ValueString()
	})
	if i < 0 {
		return false
	}
	m.Role = types.StringValue(string((*got.JSON200)[i].Role))
	return true
}

type organizationMemberResource struct {
	apiResource
}

var _ resource.ResourceWithImportState = &organizationMemberResource{}

func newOrganizationMemberResource() resource.Resource {
	return &organizationMemberResource{}
}

func (r *organizationMemberResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_organization_member"
}

func (r *organizationMemberResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Makes a user a member of an organization. Deleting it also takes away the user's permissions on the repositories of the organization, and the tokens they issued for it.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationText,
				PlanModifiers:       replace,
			},
			"username": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: usernameText,
				PlanModifiers:       replace,
			},
			"role": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: roleText,
				Validators:          []validator.String{stringvalidator.OneOf(string(client.RoleAdmin), string(client.RoleMember))},
			},
		},
	}
}

func (r *organizationMemberResource) set(
	ctx context.Context,
	diags *diag.Diagnostics,
	m organizationMemberModel,
) bool {
	set, err := r.api.SetMemberWithResponse(ctx, m.Organization.ValueString(), m.Username.ValueString(), client.MemberRole{Role: client.Role(m.Role.ValueString())})
	return answered(diags, "set the member of the organization", set, err, http.StatusNoContent)
}

// Create refuses a user who already is a member: the API would replace their role without a word. It has no conditional
// creation, so a membership given between the two calls is still replaced.
func (r *organizationMemberResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan organizationMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current := plan
	if readMember(ctx, r.api, &resp.Diagnostics, &current) {
		resp.Diagnostics.AddError("Already a member of the organization", fmt.Sprintf("The user has the role %s in it. Import the membership to manage it here, with the identifier %s.", current.Role.ValueString(), importID(plan.Organization, plan.Username)))
	}
	if resp.Diagnostics.HasError() || !r.set(ctx, &resp.Diagnostics, plan) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *organizationMemberResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state organizationMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found := readMember(ctx, r.api, &resp.Diagnostics, &state)
	if resp.Diagnostics.HasError() {
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *organizationMemberResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan organizationMemberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.set(ctx, &resp.Diagnostics, plan) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *organizationMemberResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state organizationMemberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	removed, err := r.api.RemoveMemberWithResponse(ctx, state.Organization.ValueString(), state.Username.ValueString())
	if !gone(removed, err) {
		answered(&resp.Diagnostics, "remove the member of the organization", removed, err, http.StatusNoContent)
	}
}

func (r *organizationMemberResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "username")
}

type organizationMemberDataSource struct {
	apiDataSource
}

func newOrganizationMemberDataSource() datasource.DataSource {
	return &organizationMemberDataSource{}
}

func (d *organizationMemberDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_organization_member"
}

func (d *organizationMemberDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads the role of a user in an organization.",
		Attributes: map[string]dsschema.Attribute{
			"organization": dsschema.StringAttribute{Required: true, MarkdownDescription: organizationText},
			"username":     dsschema.StringAttribute{Required: true, MarkdownDescription: usernameText},
			"role":         dsschema.StringAttribute{Computed: true, MarkdownDescription: roleText},
		},
	}
}

func (d *organizationMemberDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m organizationMemberModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !readMember(ctx, d.api, &resp.Diagnostics, &m) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("Not a member of the organization", fmt.Sprintf("%s is not a member of %s, or the credentials do not administer it.", m.Username.ValueString(), m.Organization.ValueString()))
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
