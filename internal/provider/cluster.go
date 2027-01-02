// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"net/http"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	clusterNameText   = "The name of the cluster."
	clusterAPIText    = "The `https` URL of its API server."
	clusterCAText     = "The PEM of the authorities the certificate of its API server chains to, such as the `ca.crt` of a service account; those of the system when left out."
	clusterAccessText = "The token of a service account allowed to list pods, replicationcontrollers, deployments, replicasets, statefulsets, daemonsets, jobs and cronjobs in every namespace, never stored in the state nor in the plan."
	clusterPlacesText = " An internal address must be in the `ALVENIA_PROXY_ALLOW_NETWORKS` of the server."
)

type clusterModel struct {
	Organization  types.String `tfsdk:"organization"`
	Name          types.String `tfsdk:"name"`
	APIURL        types.String `tfsdk:"api_url"`
	CACertificate types.String `tfsdk:"ca_certificate"`
}

type clusterResourceModel struct {
	clusterModel
	TokenWO        types.String `tfsdk:"token_wo"`
	TokenWOVersion types.Int64  `tfsdk:"token_wo_version"`
}

type clusterDataSourceModel struct {
	clusterModel
	ScannedAt types.String `tfsdk:"scanned_at"`
	ScanError types.String `tfsdk:"scan_error"`
	Images    types.Int64  `tfsdk:"images"`
}

func (m *clusterModel) fill(
	c client.Cluster,
) {
	m.Name = types.StringValue(c.Name)
	m.APIURL = types.StringValue(c.ApiUrl)
	m.CACertificate = optional(c.CaCertificate)
}

type clusterResource struct {
	apiResource
}

var (
	_ resource.ResourceWithImportState = &clusterResource{}
	_ resource.ResourceWithModifyPlan  = &clusterResource{}
)

func newClusterResource() resource.Resource {
	return &clusterResource{}
}

func (r *clusterResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_cluster"
}

func (r *clusterResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A Kubernetes cluster of an organization: the cleanup of its Docker repositories spares the images the cluster uses. **Until a first scan succeeds, and while the last one failed, the Docker repositories of the organization are not cleaned**: the data source `alvenia_cluster` tells how it went.\n\nOnce a cluster is deleted, what it uses is no longer kept from the cleanup.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationText + " Changing it replaces the cluster.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: clusterNameText + " Changing it replaces the cluster.",
				PlanModifiers:       replace,
			},
			"api_url": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: clusterAPIText + clusterPlacesText,
			},
			"ca_certificate": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: clusterCAText,
				Validators:          notEmpty,
			},
			"token_wo": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				WriteOnly:           true,
				MarkdownDescription: clusterAccessText + " Required to declare the cluster; a later change is sent when `token_wo_version` changes.",
				Validators:          notEmpty,
			},
			"token_wo_version": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "To change with `token_wo`: Terraform cannot tell by itself that a value it does not store changed.",
			},
		},
	}
}

// ModifyPlan asks while planning for the token a cluster is declared with, or that its version says changed.
func (r *clusterResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	requireSecret(ctx, req, resp, "token_wo", "token_wo_version", "A cluster is declared with a token.")
}

func (r *clusterResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan clusterResourceModel
	var token types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("token_wo"), &token)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateClusterWithResponse(ctx, plan.Organization.ValueString(), client.ClusterCreate{
		Name:          plan.Name.ValueString(),
		ApiUrl:        plan.APIURL.ValueString(),
		CaCertificate: plan.CACertificate.ValueStringPointer(),
		Token:         token.ValueString(),
	})
	if !answered(&resp.Diagnostics, "declare the cluster", created, err, http.StatusCreated) {
		return
	}
	plan.fill(*created.JSON201)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *clusterResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state clusterResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetClusterWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the cluster", got, err, http.StatusOK) {
		return
	}
	state.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Update sends every setting, which the API replaces, but for a token that stays the same: left out, it is kept.
func (r *clusterResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan, state clusterResourceModel
	var token types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("token_wo"), &token)...)
	if resp.Diagnostics.HasError() {
		return
	}
	change := client.ClusterUpdate{ApiUrl: plan.APIURL.ValueString(), CaCertificate: plan.CACertificate.ValueStringPointer()}
	if !plan.TokenWOVersion.Equal(state.TokenWOVersion) {
		change.Token = token.ValueStringPointer()
	}
	updated, err := r.api.UpdateClusterWithResponse(ctx, plan.Organization.ValueString(), plan.Name.ValueString(), change)
	if !answered(&resp.Diagnostics, "update the cluster", updated, err, http.StatusOK) {
		return
	}
	plan.fill(*updated.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *clusterResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state clusterResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleted, err := r.api.DeleteClusterWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if !gone(deleted, err) {
		answered(&resp.Diagnostics, "delete the cluster", deleted, err, http.StatusNoContent)
	}
}

func (r *clusterResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "name")
}

type clusterDataSource struct {
	apiDataSource
}

func newClusterDataSource() datasource.DataSource {
	return &clusterDataSource{}
}

func (d *clusterDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_cluster"
}

func (d *clusterDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads a Kubernetes cluster of an organization, its token left out, and how its last scan went.",
		Attributes: map[string]dsschema.Attribute{
			"organization":   dsschema.StringAttribute{Required: true, MarkdownDescription: organizationText},
			"name":           dsschema.StringAttribute{Required: true, MarkdownDescription: clusterNameText},
			"api_url":        dsschema.StringAttribute{Computed: true, MarkdownDescription: clusterAPIText},
			"ca_certificate": dsschema.StringAttribute{Computed: true, MarkdownDescription: "The PEM of the authorities the certificate of its API server chains to; null for those of the system."},
			"scanned_at":     dsschema.StringAttribute{Computed: true, MarkdownDescription: "When its last successful scan ended (RFC 3339); null before the first."},
			"scan_error":     dsschema.StringAttribute{Computed: true, MarkdownDescription: "Why its last scan failed, null once one succeeds; meanwhile, the Docker repositories of the organization are not cleaned."},
			"images":         dsschema.Int64Attribute{Computed: true, MarkdownDescription: "How many images of the organization's repositories its workloads used at its last scan, a tag and a digest counting apart."},
		},
	}
}

func (d *clusterDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m clusterDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := d.api.GetClusterWithResponse(ctx, m.Organization.ValueString(), m.Name.ValueString())
	if !answered(&resp.Diagnostics, "read the cluster", got, err, http.StatusOK) {
		return
	}
	m.fill(*got.JSON200)
	m.ScannedAt = instant(got.JSON200.ScannedAt)
	m.ScanError = optional(got.JSON200.ScanError)
	m.Images = types.Int64Value(int64(got.JSON200.Images))
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
