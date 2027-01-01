// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"net/http"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	usernameText = "The name the user signs in with."
	adminText    = "Administrator of the platform: organizations and accounts, but no repository."
	disabledText = "A disabled account can neither sign in nor use its tokens; it keeps its memberships and permissions."
)

type userModel struct {
	Username types.String `tfsdk:"username"`
	Admin    types.Bool   `tfsdk:"admin"`
	Disabled types.Bool   `tfsdk:"disabled"`
}

func (m *userModel) fill(
	u client.User,
) {
	m.Username = types.StringValue(u.Username)
	m.Admin = types.BoolValue(u.Admin)
	m.Disabled = types.BoolValue(u.Disabled)
}

type userResourceModel struct {
	userModel
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
}

type userResource struct {
	apiResource
}

var (
	_ resource.ResourceWithImportState = &userResource{}
	_ resource.ResourceWithModifyPlan  = &userResource{}
)

func newUserResource() resource.Resource {
	return &userResource{}
}

func (r *userResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_user"
}

func (r *userResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An account of the platform. Managing accounts needs the platform administrator's `username` and `password` in the provider: a token never carries that right. An account reaches nothing until it is a member of an organization (`alvenia_organization_member`).",
		Attributes: map[string]schema.Attribute{
			"username": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: usernameText + " Changing it replaces the account.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"password_wo": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				WriteOnly:           true,
				MarkdownDescription: "The password, 12 characters at least, never stored in the state nor in the plan. Required to create the account; a later change is sent when `password_wo_version` changes.",
			},
			"password_wo_version": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "To change with `password_wo`: Terraform cannot tell by itself that a value it does not store changed.",
			},
			"admin": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: adminText + " `false` by default.",
			},
			"disabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: disabledText + " `false` by default.",
			},
		},
	}
}

// ModifyPlan asks while planning for the password an account is created with, or that its version says changed.
func (r *userResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		return
	}
	at, version := path.Root("password_wo"), path.Root("password_wo_version")
	var password types.String
	var planned, current types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, at, &password)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, version, &planned)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, version, &current)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if req.State.Raw.IsNull() && password.IsNull() {
		resp.Diagnostics.AddAttributeError(at, "Missing password", "An account is created with a password.")
		return
	}
	refuseUnsentSecret(&resp.Diagnostics, at, password, planned, current)
}

func (r *userResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan userResourceModel
	var password types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &password)...)
	if resp.Diagnostics.HasError() {
		return
	}
	disabled := plan.Disabled.ValueBool()
	created, err := r.api.CreateUserWithResponse(ctx, client.UserCreate{
		Username: plan.Username.ValueString(),
		Password: password.ValueString(),
		Admin:    plan.Admin.ValueBoolPointer(),
	})
	if !answered(&resp.Diagnostics, "create the user", created, err, http.StatusCreated) {
		return
	}
	plan.fill(*created.JSON201)
	// Kept before the next call: an account created but not disabled must not be lost if that call fails.
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	if !disabled || resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.api.UpdateUserWithResponse(ctx, plan.Username.ValueString(), client.UserUpdate{
		Admin:    plan.Admin.ValueBool(),
		Disabled: &disabled,
	})
	if !answered(&resp.Diagnostics, "disable the user", updated, err, http.StatusOK) {
		return
	}
	plan.fill(*updated.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *userResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetUserWithResponse(ctx, state.Username.ValueString())
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the user", got, err, http.StatusOK) {
		return
	}
	state.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *userResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan, state userResourceModel
	var password types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &password)...)
	if resp.Diagnostics.HasError() {
		return
	}
	change := client.UserUpdate{Admin: plan.Admin.ValueBool(), Disabled: plan.Disabled.ValueBoolPointer()}
	if !plan.PasswordWOVersion.Equal(state.PasswordWOVersion) {
		change.Password = password.ValueStringPointer()
	}
	updated, err := r.api.UpdateUserWithResponse(ctx, plan.Username.ValueString(), change)
	if !answered(&resp.Diagnostics, "update the user", updated, err, http.StatusOK) {
		return
	}
	plan.fill(*updated.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *userResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state userResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleted, err := r.api.DeleteUserWithResponse(ctx, state.Username.ValueString())
	if !gone(deleted, err) {
		answered(&resp.Diagnostics, "delete the user", deleted, err, http.StatusNoContent)
	}
}

func (r *userResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "username")
}

type userDataSource struct {
	apiDataSource
}

func newUserDataSource() datasource.DataSource {
	return &userDataSource{}
}

func (d *userDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_user"
}

func (d *userDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads an account of the platform, with the platform administrator's `username` and `password` in the provider.",
		Attributes: map[string]dsschema.Attribute{
			"username": dsschema.StringAttribute{Required: true, MarkdownDescription: usernameText},
			"admin":    dsschema.BoolAttribute{Computed: true, MarkdownDescription: adminText},
			"disabled": dsschema.BoolAttribute{Computed: true, MarkdownDescription: disabledText},
		},
	}
}

func (d *userDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m userModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := d.api.GetUserWithResponse(ctx, m.Username.ValueString())
	if !answered(&resp.Diagnostics, "read the user", got, err, http.StatusOK) {
		return
	}
	m.fill(*got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
