// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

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
	sharingOwnerText         = "The slug of the organization that owns the blob store."
	sharingText              = "`none` serves the owner alone, `all` every organization below it, `selected` those of `organizations` and the ones below them."
	sharingOrganizationsText = "The slugs of the organizations below the owner that a `selected` sharing serves."
)

type blobStoreSharingModel struct {
	Organization  types.String `tfsdk:"organization"`
	BlobStore     types.String `tfsdk:"blob_store"`
	Sharing       types.String `tfsdk:"sharing"`
	Organizations types.Set    `tfsdk:"organizations"`
}

type blobStoreSharingDataSourceModel struct {
	blobStoreSharingModel
	StillUsedBy types.List `tfsdk:"still_used_by"`
}

func (m *blobStoreSharingModel) fill(
	ctx context.Context,
	diags *diag.Diagnostics,
	s client.BlobStoreSharingState,
) {
	m.Sharing = types.StringValue(string(s.Sharing))
	m.Organizations = nameSet(ctx, diags, m.Organizations, &s.Organizations)
}

type blobStoreSharingResource struct {
	apiResource
}

var _ resource.ResourceWithImportState = &blobStoreSharingResource{}

func newBlobStoreSharingResource() resource.Resource {
	return &blobStoreSharingResource{}
}

func (r *blobStoreSharingResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_blob_store_sharing"
}

func (r *blobStoreSharingResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Which organizations below its owner a blob store serves. Without this resource, a blob store serves its owner alone, which deleting it restores.\n\nRepositories that already store in a blob store keep working once their organization may no longer use it: a warning names them, as does the data source `alvenia_blob_store_sharing`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: sharingOwnerText,
				PlanModifiers:       replace,
			},
			"blob_store": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: blobStoreNameText,
				PlanModifiers:       replace,
			},
			"sharing": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: sharingText,
				Validators: []validator.String{stringvalidator.OneOf(
					string(client.BlobStoreSharingSharingNone),
					string(client.BlobStoreSharingSharingAll),
					string(client.BlobStoreSharingSharingSelected),
				)},
			},
			"organizations": schema.SetAttribute{
				Optional:            true,
				ElementType:         types.StringType,
				MarkdownDescription: sharingOrganizationsText + " At least one, and for that sharing only.",
			},
		},
	}
}

// share sets the sharing of m, and warns of the repositories it leaves in the blob store without leave.
func (r *blobStoreSharingResource) share(
	ctx context.Context,
	diags *diag.Diagnostics,
	m *blobStoreSharingModel,
) bool {
	body := client.BlobStoreSharing{Sharing: client.BlobStoreSharingSharing(m.Sharing.ValueString()), Organizations: namesIn(ctx, diags, m.Organizations)}
	if diags.HasError() {
		return false
	}
	set, err := r.api.SetBlobStoreSharingWithResponse(ctx, m.Organization.ValueString(), m.BlobStore.ValueString(), body)
	if !answered(diags, "share the blob store", set, err, http.StatusOK) {
		return false
	}
	if left := set.JSON200.StillUsedBy; len(left) > 0 {
		diags.AddWarning("Repositories still store in a blob store their organization may no longer use", fmt.Sprintf("They keep working in %s: %s.", m.BlobStore.ValueString(), strings.Join(left, ", ")))
	}
	m.fill(ctx, diags, *set.JSON200)
	return true
}

// Create refuses a blob store already shared: the API would replace its sharing without a word. It has no conditional
// change, so a sharing set between the two calls is still replaced.
func (r *blobStoreSharingResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan blobStoreSharingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.api.GetBlobStoreSharingWithResponse(ctx, plan.Organization.ValueString(), plan.BlobStore.ValueString())
	if !answered(&resp.Diagnostics, "read the sharing of the blob store", current, err, http.StatusOK) {
		return
	}
	if current.JSON200.Sharing != client.BlobStoreSharingStateSharingNone {
		resp.Diagnostics.AddError("The blob store is already shared", fmt.Sprintf("Its sharing is %s. Import it to manage it here, with the identifier %s.", current.JSON200.Sharing, importID(plan.Organization, plan.BlobStore)))
		return
	}
	if r.share(ctx, &resp.Diagnostics, &plan) {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *blobStoreSharingResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state blobStoreSharingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetBlobStoreSharingWithResponse(ctx, state.Organization.ValueString(), state.BlobStore.ValueString())
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the sharing of the blob store", got, err, http.StatusOK) {
		return
	}
	state.fill(ctx, &resp.Diagnostics, *got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *blobStoreSharingResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan blobStoreSharingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !resp.Diagnostics.HasError() && r.share(ctx, &resp.Diagnostics, &plan) {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

// Delete gives the blob store back to its owner alone.
func (r *blobStoreSharingResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state blobStoreSharingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetBlobStoreSharingWithResponse(ctx, state.Organization.ValueString(), state.BlobStore.ValueString())
	if gone(got, err) {
		return
	}
	state.Sharing = types.StringValue(string(client.BlobStoreSharingSharingNone))
	state.Organizations = types.SetNull(types.StringType)
	r.share(ctx, &resp.Diagnostics, &state)
}

func (r *blobStoreSharingResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "blob_store")
}

type blobStoreSharingDataSource struct {
	apiDataSource
}

func newBlobStoreSharingDataSource() datasource.DataSource {
	return &blobStoreSharingDataSource{}
}

func (d *blobStoreSharingDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_blob_store_sharing"
}

func (d *blobStoreSharingDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads which organizations below its owner a blob store serves.",
		Attributes: map[string]dsschema.Attribute{
			"organization":  dsschema.StringAttribute{Required: true, MarkdownDescription: sharingOwnerText},
			"blob_store":    dsschema.StringAttribute{Required: true, MarkdownDescription: blobStoreNameText},
			"sharing":       dsschema.StringAttribute{Computed: true, MarkdownDescription: sharingText},
			"organizations": dsschema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: sharingOrganizationsText + " Empty for any other."},
			"still_used_by": dsschema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The repositories, as `organization/repository`, that store in the blob store though their organization may no longer use it."},
		},
	}
}

func (d *blobStoreSharingDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m blobStoreSharingDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := d.api.GetBlobStoreSharingWithResponse(ctx, m.Organization.ValueString(), m.BlobStore.ValueString())
	if !answered(&resp.Diagnostics, "read the sharing of the blob store", got, err, http.StatusOK) {
		return
	}
	// Empty rather than null, for the configurations that go through it.
	m.Organizations = types.SetValueMust(types.StringType, nil)
	m.fill(ctx, &resp.Diagnostics, *got.JSON200)
	left, diags := types.ListValueFrom(ctx, types.StringType, got.JSON200.StillUsedBy)
	resp.Diagnostics.Append(diags...)
	m.StillUsedBy = left
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
