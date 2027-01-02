// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"net/http"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	policyNameText    = "The name of the policy."
	policyFormatText  = "The format of the repositories the policy applies to; every format when left out."
	unusedDaysText    = "Selects what nothing downloaded, nor wrote, for this many days."
	publishedDaysText = "Selects what was published, or last written, this many days ago; in a proxy, a file is published when first cached."
	releaseTypeText   = "Selects the versions of this kind, `release` or `prerelease`, as their format tells them apart; a format that does not, such as Docker, then has nothing selected."
	namePatternText   = "A regular expression, in the syntax of Go, selecting the components whose namespace/name, or the files whose path, it matches."
	keepVersionsText  = "Keeps this many of the newest versions of each component, by their last publication; with the other criteria, only older ones are selected."
	keepPatternText   = "A regular expression, in the syntax of Go, naming the versions, or the paths of files, the policy never deletes, such as `^(latest|prod-.*)$`."
)

type cleanupPolicyModel struct {
	Organization  types.String `tfsdk:"organization"`
	Name          types.String `tfsdk:"name"`
	Format        types.String `tfsdk:"format"`
	UnusedDays    types.Int64  `tfsdk:"unused_days"`
	PublishedDays types.Int64  `tfsdk:"published_days"`
	ReleaseType   types.String `tfsdk:"release_type"`
	NamePattern   types.String `tfsdk:"name_pattern"`
	KeepVersions  types.Int64  `tfsdk:"keep_versions"`
	KeepPattern   types.String `tfsdk:"keep_pattern"`
}

func (m *cleanupPolicyModel) fill(
	p client.CleanupPolicy,
) {
	m.Name = types.StringValue(p.Name)
	m.Format = optional(p.Format)
	m.UnusedDays = optionalNumber(p.UnusedDays)
	m.PublishedDays = optionalNumber(p.PublishedDays)
	m.ReleaseType = optional(p.ReleaseType)
	m.NamePattern = optional(p.NamePattern)
	m.KeepVersions = optionalNumber(p.KeepVersions)
	m.KeepPattern = optional(p.KeepPattern)
}

// policy is m as the API takes it, to create or to replace it.
func (m *cleanupPolicyModel) policy() client.CleanupPolicy {
	return client.CleanupPolicy{
		Name:          m.Name.ValueString(),
		Format:        (*client.Format)(m.Format.ValueStringPointer()),
		UnusedDays:    whole(m.UnusedDays),
		PublishedDays: whole(m.PublishedDays),
		ReleaseType:   (*client.CleanupPolicyReleaseType)(m.ReleaseType.ValueStringPointer()),
		NamePattern:   m.NamePattern.ValueStringPointer(),
		KeepVersions:  whole(m.KeepVersions),
		KeepPattern:   m.KeepPattern.ValueStringPointer(),
	}
}

type cleanupPolicyResource struct {
	apiResource
}

var _ resource.ResourceWithImportState = &cleanupPolicyResource{}

func newCleanupPolicyResource() resource.Resource {
	return &cleanupPolicyResource{}
}

func (r *cleanupPolicyResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_cleanup_policy"
}

func (r *cleanupPolicyResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "What Alvenia deletes in the repositories of an organization that name it in their `cleanup_policies`, and what it keeps. A policy deletes what matches **every** criterion it sets, at least one of `unused_days`, `published_days`, `release_type`, `name_pattern` and `keep_versions`.\n\nDeleting a policy is refused while a repository uses it. Terraform deletes a policy before it updates the repositories that named it: to remove both at once, apply `lifecycle { create_before_destroy = true }` to the policy first, which reverses that order.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationText + " Changing it replaces the policy.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: policyNameText + " `collected` is reserved. Changing it replaces the policy.",
				PlanModifiers:       replace,
			},
			"format": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: policyFormatText + " Refused while a repository of another format uses the policy.",
				Validators:          []validator.String{formatValidator{}},
			},
			"unused_days":    schema.Int64Attribute{Optional: true, MarkdownDescription: unusedDaysText},
			"published_days": schema.Int64Attribute{Optional: true, MarkdownDescription: publishedDaysText},
			"release_type": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: releaseTypeText,
				Validators:          []validator.String{stringvalidator.OneOf(string(client.Release), string(client.Prerelease))},
			},
			"name_pattern":  schema.StringAttribute{Optional: true, MarkdownDescription: namePatternText, Validators: notEmpty},
			"keep_versions": schema.Int64Attribute{Optional: true, MarkdownDescription: keepVersionsText},
			"keep_pattern":  schema.StringAttribute{Optional: true, MarkdownDescription: keepPatternText, Validators: notEmpty},
		},
	}
}

func (r *cleanupPolicyResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan cleanupPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateCleanupPolicyWithResponse(ctx, plan.Organization.ValueString(), plan.policy())
	if !answered(&resp.Diagnostics, "create the cleanup policy", created, err, http.StatusCreated) {
		return
	}
	plan.fill(*created.JSON201)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *cleanupPolicyResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state cleanupPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetCleanupPolicyWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the cleanup policy", got, err, http.StatusOK) {
		return
	}
	state.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *cleanupPolicyResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan cleanupPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.api.UpdateCleanupPolicyWithResponse(ctx, plan.Organization.ValueString(), plan.Name.ValueString(), plan.policy())
	if !answered(&resp.Diagnostics, "update the cleanup policy", updated, err, http.StatusOK) {
		return
	}
	plan.fill(*updated.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *cleanupPolicyResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state cleanupPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleted, err := r.api.DeleteCleanupPolicyWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if !gone(deleted, err) {
		answered(&resp.Diagnostics, "delete the cleanup policy", deleted, err, http.StatusNoContent)
	}
}

func (r *cleanupPolicyResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "name")
}

type cleanupPolicyDataSource struct {
	apiDataSource
}

func newCleanupPolicyDataSource() datasource.DataSource {
	return &cleanupPolicyDataSource{}
}

func (d *cleanupPolicyDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_cleanup_policy"
}

func (d *cleanupPolicyDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads a cleanup policy of an organization. A criterion it does not set is null.",
		Attributes: map[string]dsschema.Attribute{
			"organization":   dsschema.StringAttribute{Required: true, MarkdownDescription: organizationText},
			"name":           dsschema.StringAttribute{Required: true, MarkdownDescription: policyNameText},
			"format":         dsschema.StringAttribute{Computed: true, MarkdownDescription: "The format of the repositories the policy applies to; null for every format."},
			"unused_days":    dsschema.Int64Attribute{Computed: true, MarkdownDescription: unusedDaysText},
			"published_days": dsschema.Int64Attribute{Computed: true, MarkdownDescription: publishedDaysText},
			"release_type":   dsschema.StringAttribute{Computed: true, MarkdownDescription: releaseTypeText},
			"name_pattern":   dsschema.StringAttribute{Computed: true, MarkdownDescription: namePatternText},
			"keep_versions":  dsschema.Int64Attribute{Computed: true, MarkdownDescription: keepVersionsText},
			"keep_pattern":   dsschema.StringAttribute{Computed: true, MarkdownDescription: keepPatternText},
		},
	}
}

func (d *cleanupPolicyDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m cleanupPolicyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := d.api.GetCleanupPolicyWithResponse(ctx, m.Organization.ValueString(), m.Name.ValueString())
	if !answered(&resp.Diagnostics, "read the cleanup policy", got, err, http.StatusOK) {
		return
	}
	m.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
