// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	slugText             = "The slug of the organization, which names it in addresses and in the other resources."
	organizationNameText = "The name of the organization, as Alvenia displays it."
	neverChangesText     = " It never changes once the organization is created."
)

type organizationModel struct {
	Slug   types.String `tfsdk:"slug"`
	Name   types.String `tfsdk:"name"`
	Parent types.String `tfsdk:"parent"`
}

// readOrganization looks m up among the organizations the credentials see and fills it; found is false when it is not
// there. Read on its own, an organization does not exist for a platform administrator who is not in it, its creator
// included.
func readOrganization(
	ctx context.Context,
	api *client.ClientWithResponses,
	diags *diag.Diagnostics,
	m *organizationModel,
) (found bool) {
	got, err := api.ListOrganizationsWithResponse(ctx)
	if !answered(diags, "read the organizations", got, err, http.StatusOK) {
		return false
	}
	i := slices.IndexFunc(*got.JSON200, func(o client.Organization) bool {
		return o.Slug == m.Slug.ValueString()
	})
	if i < 0 {
		return false
	}
	m.Name = types.StringValue((*got.JSON200)[i].Name)
	m.Parent = types.StringPointerValue((*got.JSON200)[i].Parent)
	return true
}

type organizationResource struct {
	apiResource
}

var (
	_ resource.ResourceWithImportState = &organizationResource{}
	_ resource.ResourceWithModifyPlan  = &organizationResource{}
)

func newOrganizationResource() resource.Resource {
	return &organizationResource{}
}

func (r *organizationResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_organization"
}

func (r *organizationResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An organization, which owns repositories and blob stores. The platform administrator creates and deletes a root organization, signed in with a username and a password; an administrator of the parent, one under it. Creating an organization does not make its creator a member: to manage its blob stores and repositories with the same credentials, make them an administrator of it first, with `alvenia_organization_member`.\n\nDeleting an organization also deletes its memberships and the tokens issued for it. It is refused while the organization has sub-organizations, repositories or blob stores.",
		Attributes: map[string]schema.Attribute{
			"slug": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: slugText + " Changing it replaces the organization, **which deletes its memberships and the tokens issued for it**.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationNameText + neverChangesText,
			},
			"parent": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The slug of the organization to create it under; a root organization when left out." + neverChangesText,
			},
		},
	}
}

// refuseChange adds to diags the changes Alvenia has no way to make; a value not known yet is checked again when the
// change is applied.
func (m *organizationModel) refuseChange(
	diags *diag.Diagnostics,
	state organizationModel,
) {
	if !m.Slug.Equal(state.Slug) {
		return
	}
	for name, values := range map[string][2]types.String{
		"name":   {m.Name, state.Name},
		"parent": {m.Parent, state.Parent},
	} {
		if !values[0].IsUnknown() && !values[0].Equal(values[1]) {
			diags.AddAttributeError(path.Root(name), "Alvenia can neither rename nor move an organization", fmt.Sprintf("Its %s is %s. Replacing the organization would delete its memberships and the tokens issued for it: declare another one, under another slug.", name, values[1]))
		}
	}
}

func (r *organizationResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state organizationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.refuseChange(&resp.Diagnostics, state)
}

func (r *organizationResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan organizationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateOrganizationWithResponse(ctx, client.OrganizationCreate{
		Slug:   plan.Slug.ValueString(),
		Name:   plan.Name.ValueString(),
		Parent: plan.Parent.ValueStringPointer(),
	})
	if !answered(&resp.Diagnostics, "create the organization", created, err, http.StatusCreated) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *organizationResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state organizationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found := readOrganization(ctx, r.api, &resp.Diagnostics, &state)
	if resp.Diagnostics.HasError() {
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update has nothing to send: it only runs for a value the plan did not know, which must turn out unchanged.
func (r *organizationResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan, state organizationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.refuseChange(&resp.Diagnostics, state)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete does not take "not found" for deleted at once: the API also answers it to credentials that see the
// organization and may not delete it.
func (r *organizationResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state organizationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleted, err := r.api.DeleteOrganizationWithResponse(ctx, state.Slug.ValueString())
	if gone(deleted, err) && !readOrganization(ctx, r.api, &resp.Diagnostics, &state) {
		return
	}
	answered(&resp.Diagnostics, "delete the organization", deleted, err, http.StatusNoContent)
}

func (r *organizationResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "slug")
}

type organizationDataSource struct {
	apiDataSource
}

func newOrganizationDataSource() datasource.DataSource {
	return &organizationDataSource{}
}

func (d *organizationDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_organization"
}

func (d *organizationDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads an organization the credentials see.",
		Attributes: map[string]dsschema.Attribute{
			"slug":   dsschema.StringAttribute{Required: true, MarkdownDescription: slugText},
			"name":   dsschema.StringAttribute{Computed: true, MarkdownDescription: organizationNameText},
			"parent": dsschema.StringAttribute{Computed: true, MarkdownDescription: "The slug of the organization above it; null for a root organization."},
		},
	}
}

func (d *organizationDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m organizationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !readOrganization(ctx, d.api, &resp.Diagnostics, &m) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("No such organization", fmt.Sprintf("%s does not exist, or the credentials do not see it.", m.Slug.ValueString()))
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
