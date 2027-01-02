// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"net/http"
	slashpath "path"
	"strings"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	blobStoreNameText = "The name of the blob store."
	fileText          = "A blob store on the disks of the server, which a hosted offer refuses."
	filePathText      = "The directory holding the blobs, inside the folder of the organization under the server's blob root, which a relative path is taken from."
	s3Text            = "A blob store in a bucket of an S3-compatible service."
	endpointText      = "The host, and port if any, of the S3 service."
	bucketText        = "The bucket, which must exist."
	regionText        = "The region of the bucket."
	prefixText        = "Put before every object key."
	accessKeyText     = "The access key."
	insecureText      = "Plain HTTP instead of HTTPS."
	spoolDirText      = "Holds uploads while they are hashed, inside the folder of the organization under the server's blob root, which a relative path is taken from; the system temporary directory when left out."
	neverMovesText    = " It never changes once the blob store is created."
)

type fileModel struct {
	Path types.String `tfsdk:"path"`
}

type s3Model struct {
	Endpoint  types.String `tfsdk:"endpoint"`
	Bucket    types.String `tfsdk:"bucket"`
	Region    types.String `tfsdk:"region"`
	Prefix    types.String `tfsdk:"prefix"`
	AccessKey types.String `tfsdk:"access_key"`
	Insecure  types.Bool   `tfsdk:"insecure"`
	SpoolDir  types.String `tfsdk:"spool_dir"`
}

type s3ResourceModel struct {
	s3Model
	SecretKeyWO        types.String `tfsdk:"secret_key_wo"`
	SecretKeyWOVersion types.Int64  `tfsdk:"secret_key_wo_version"`
}

type blobStoreModel struct {
	Organization types.String         `tfsdk:"organization"`
	Name         types.String         `tfsdk:"name"`
	File         *fileModel           `tfsdk:"file"`
	S3           *s3Model             `tfsdk:"s3"`
	Usage        *blobStoreUsageModel `tfsdk:"usage"`
}

type blobStoreUsageModel struct {
	BlobCount types.Int64 `tfsdk:"blob_count"`
	Size      types.Int64 `tfsdk:"size"`
}

type blobStoreResourceModel struct {
	Organization types.String     `tfsdk:"organization"`
	Name         types.String     `tfsdk:"name"`
	File         *fileModel       `tfsdk:"file"`
	S3           *s3ResourceModel `tfsdk:"s3"`
}

// samePath reports whether a and b name one directory of org: the server answers the absolute path of a relative one,
// taken from the folder named after the organization.
func samePath(
	org string,
	a string,
	b string,
) bool {
	a, b = slashpath.Clean(a), slashpath.Clean(b)
	if slashpath.IsAbs(a) == slashpath.IsAbs(b) {
		return a == b
	}
	if slashpath.IsAbs(a) {
		a, b = b, a
	}
	// The server refuses a relative path that leaves the folder.
	if a == ".." || strings.HasPrefix(a, "../") {
		return false
	}
	return strings.HasSuffix(b, "/"+slashpath.Join(org, a))
}

// servedPath is the path the server answers, written as configured when both name one directory.
func servedPath(
	org types.String,
	configured types.String,
	served *string,
) types.String {
	if served != nil && !configured.IsNull() && samePath(org.ValueString(), configured.ValueString(), *served) {
		return configured
	}
	return optional(served)
}

// optional is a setting the API leaves out, or answers empty, when it has none.
func optional[T ~string](
	v *T,
) types.String {
	if v == nil || *v == "" {
		return types.StringNull()
	}
	return types.StringValue(string(*v))
}

func (m *s3Model) fill(
	org types.String,
	c client.S3BlobStoreConfig,
) {
	m.Endpoint = types.StringValue(c.Endpoint)
	m.Bucket = types.StringValue(c.Bucket)
	m.Region = optional(c.Region)
	m.Prefix = optional(c.Prefix)
	m.AccessKey = optional(c.AccessKey)
	m.Insecure = types.BoolValue(c.Insecure != nil && *c.Insecure)
	m.SpoolDir = servedPath(org, m.SpoolDir, c.SpoolDir)
}

// fill reads what the API answers into m, whose present settings say how the configuration writes the paths, and returns
// what the blob store holds.
func (m *blobStoreResourceModel) fill(
	diags *diag.Diagnostics,
	b client.BlobStore,
) (usage *client.BlobStoreUsage) {
	v, err := b.ValueByDiscriminator()
	if err != nil {
		diags.AddError("Unknown blob store type", err.Error())
		return nil
	}
	switch store := v.(type) {
	case client.FileBlobStore:
		if m.File == nil {
			m.File = &fileModel{}
		}
		m.File.Path = servedPath(m.Organization, m.File.Path, &store.Config.Path)
		m.S3 = nil
		usage = store.Usage
	case client.S3BlobStore:
		if m.S3 == nil {
			m.S3 = &s3ResourceModel{}
		}
		m.S3.fill(m.Organization, store.Config)
		m.File = nil
		usage = store.Usage
	}
	return usage
}

type blobStoreResource struct {
	apiResource
}

var (
	_ resource.ResourceWithConfigValidators = &blobStoreResource{}
	_ resource.ResourceWithImportState      = &blobStoreResource{}
	_ resource.ResourceWithModifyPlan       = &blobStoreResource{}
)

func newBlobStoreResource() resource.Resource {
	return &blobStoreResource{}
}

func (r *blobStoreResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_blob_store"
}

func (r *blobStoreResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Where the content of an organization's repositories is stored. Alvenia cannot move a blob store: a plan changing where its data lives is refused. Deleting one is refused while a repository uses it or while it holds blobs, which stay some time after the repository they came from.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationText + " Changing it replaces the blob store.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: blobStoreNameText + " Changing it replaces the blob store.",
				PlanModifiers:       replace,
			},
			"file": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: fileText + " Exactly one of `file` and `s3` is set.",
				Attributes: map[string]schema.Attribute{
					"path": schema.StringAttribute{Required: true, MarkdownDescription: filePathText + neverMovesText, Validators: notEmpty},
				},
			},
			"s3": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: s3Text + " Exactly one of `file` and `s3` is set.",
				Attributes: map[string]schema.Attribute{
					"endpoint":   schema.StringAttribute{Required: true, MarkdownDescription: endpointText + neverMovesText, Validators: notEmpty},
					"bucket":     schema.StringAttribute{Required: true, MarkdownDescription: bucketText + neverMovesText, Validators: notEmpty},
					"prefix":     schema.StringAttribute{Optional: true, MarkdownDescription: prefixText + neverMovesText, Validators: notEmpty},
					"region":     schema.StringAttribute{Optional: true, MarkdownDescription: regionText, Validators: notEmpty},
					"access_key": schema.StringAttribute{Optional: true, MarkdownDescription: accessKeyText, Validators: notEmpty},
					"secret_key_wo": schema.StringAttribute{
						Optional:            true,
						Sensitive:           true,
						WriteOnly:           true,
						MarkdownDescription: "The secret key, never stored in the state nor in the plan. A later change is sent when `secret_key_wo_version` changes.",
						Validators:          notEmpty,
					},
					"secret_key_wo_version": schema.Int64Attribute{
						Optional:            true,
						MarkdownDescription: "To change with `secret_key_wo`: Terraform cannot tell by itself that a value it does not store changed.",
					},
					"insecure": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						Default:             booldefault.StaticBool(false),
						MarkdownDescription: insecureText + " `false` by default.",
					},
					"spool_dir": schema.StringAttribute{Optional: true, MarkdownDescription: spoolDirText, Validators: notEmpty},
				},
			},
		},
	}
}

func (r *blobStoreResource) ConfigValidators(
	_ context.Context,
) []resource.ConfigValidator {
	return []resource.ConfigValidator{resourcevalidator.ExactlyOneOf(path.MatchRoot("file"), path.MatchRoot("s3"))}
}

// refuseMove adds to diags each change of where the data of a blob store lives; a value not known yet is checked again
// when the change is applied.
func (m *blobStoreResourceModel) refuseMove(
	diags *diag.Diagnostics,
	state blobStoreResourceModel,
) {
	const summary, detail = "Alvenia cannot move a blob store", "Its content would stay behind. Declare another blob store, under another name, for the new location."
	if !m.Organization.Equal(state.Organization) || !m.Name.Equal(state.Name) {
		return
	}
	if (m.File == nil) != (state.File == nil) {
		diags.AddError(summary, detail)
		return
	}
	if m.File != nil {
		if !m.File.Path.IsUnknown() && !samePath(m.Organization.ValueString(), m.File.Path.ValueString(), state.File.Path.ValueString()) {
			diags.AddAttributeError(path.Root("file").AtName("path"), summary, detail)
		}
		return
	}
	for name, values := range map[string][2]types.String{
		"endpoint": {m.S3.Endpoint, state.S3.Endpoint},
		"bucket":   {m.S3.Bucket, state.S3.Bucket},
		"prefix":   {m.S3.Prefix, state.S3.Prefix},
	} {
		if !values[0].IsUnknown() && !values[0].Equal(values[1]) {
			diags.AddAttributeError(path.Root("s3").AtName(name), summary, detail)
		}
	}
}

func (r *blobStoreResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state, config blobStoreResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.refuseMove(&resp.Diagnostics, state)
	if plan.S3 != nil && state.S3 != nil {
		refuseUnsentSecret(&resp.Diagnostics, path.Root("s3").AtName("secret_key_wo"), config.S3.SecretKeyWO, plan.S3.SecretKeyWOVersion, state.S3.SecretKeyWOVersion)
	}
}

func (r *blobStoreResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan, config blobStoreResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var body client.BlobStore
	var err error
	if plan.File != nil {
		err = body.FromFileBlobStore(client.FileBlobStore{
			Name:   plan.Name.ValueString(),
			Type:   client.FileBlobStoreTypeFile,
			Config: client.FileBlobStoreConfig{Path: plan.File.Path.ValueString()},
		})
	} else {
		err = body.FromS3BlobStore(client.S3BlobStore{
			Name: plan.Name.ValueString(),
			Type: client.S3BlobStoreTypeS3,
			Config: client.S3BlobStoreConfig{
				Endpoint:  plan.S3.Endpoint.ValueString(),
				Bucket:    plan.S3.Bucket.ValueString(),
				Region:    plan.S3.Region.ValueStringPointer(),
				Prefix:    plan.S3.Prefix.ValueStringPointer(),
				AccessKey: plan.S3.AccessKey.ValueStringPointer(),
				SecretKey: config.S3.SecretKeyWO.ValueStringPointer(),
				Insecure:  plan.S3.Insecure.ValueBoolPointer(),
				SpoolDir:  plan.S3.SpoolDir.ValueStringPointer(),
			},
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the blob store", err.Error())
		return
	}
	created, err := r.api.CreateBlobStoreWithResponse(ctx, plan.Organization.ValueString(), body)
	if !answered(&resp.Diagnostics, "create the blob store", created, err, http.StatusCreated) {
		return
	}
	plan.fill(&resp.Diagnostics, *created.JSON201)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *blobStoreResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state blobStoreResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetBlobStoreWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the blob store", got, err, http.StatusOK) {
		return
	}
	state.fill(&resp.Diagnostics, *got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *blobStoreResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan, state, config blobStoreResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.refuseMove(&resp.Diagnostics, state)
	if resp.Diagnostics.HasError() {
		return
	}
	// A file store has nothing to send: its path never changes, only the way it is written may.
	if plan.S3 != nil {
		settings := client.S3BlobStoreSettings{
			Region:    plan.S3.Region.ValueStringPointer(),
			AccessKey: plan.S3.AccessKey.ValueStringPointer(),
			Insecure:  plan.S3.Insecure.ValueBoolPointer(),
			SpoolDir:  plan.S3.SpoolDir.ValueStringPointer(),
		}
		if !plan.S3.SecretKeyWOVersion.Equal(state.S3.SecretKeyWOVersion) {
			settings.SecretKey = config.S3.SecretKeyWO.ValueStringPointer()
		}
		updated, err := r.api.UpdateBlobStoreWithResponse(ctx, plan.Organization.ValueString(), plan.Name.ValueString(), settings)
		if !answered(&resp.Diagnostics, "update the blob store", updated, err, http.StatusOK) {
			return
		}
		plan.fill(&resp.Diagnostics, *updated.JSON200)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *blobStoreResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state blobStoreResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleted, err := r.api.DeleteBlobStoreWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if !gone(deleted, err) {
		answered(&resp.Diagnostics, "delete the blob store", deleted, err, http.StatusNoContent)
	}
}

func (r *blobStoreResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "name")
}

type blobStoreDataSource struct {
	apiDataSource
}

func newBlobStoreDataSource() datasource.DataSource {
	return &blobStoreDataSource{}
}

func (d *blobStoreDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_blob_store"
}

func (d *blobStoreDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads a blob store of an organization, its secret key left out.",
		Attributes: map[string]dsschema.Attribute{
			"organization": dsschema.StringAttribute{Required: true, MarkdownDescription: organizationText + " It must own the blob store, not only use it."},
			"name":         dsschema.StringAttribute{Required: true, MarkdownDescription: blobStoreNameText},
			"file": dsschema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: fileText,
				Attributes: map[string]dsschema.Attribute{
					"path": dsschema.StringAttribute{Computed: true, MarkdownDescription: "The directory holding the blobs."},
				},
			},
			"s3": dsschema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: s3Text,
				Attributes: map[string]dsschema.Attribute{
					"endpoint":   dsschema.StringAttribute{Computed: true, MarkdownDescription: endpointText},
					"bucket":     dsschema.StringAttribute{Computed: true, MarkdownDescription: "The bucket."},
					"region":     dsschema.StringAttribute{Computed: true, MarkdownDescription: regionText},
					"prefix":     dsschema.StringAttribute{Computed: true, MarkdownDescription: prefixText},
					"access_key": dsschema.StringAttribute{Computed: true, MarkdownDescription: accessKeyText},
					"insecure":   dsschema.BoolAttribute{Computed: true, MarkdownDescription: insecureText},
					"spool_dir":  dsschema.StringAttribute{Computed: true, MarkdownDescription: "Holds uploads while they are hashed; the system temporary directory when null."},
				},
			},
			"usage": dsschema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "What the blob store holds.",
				Attributes: map[string]dsschema.Attribute{
					"blob_count": dsschema.Int64Attribute{Computed: true, MarkdownDescription: "How many blobs, one shared by several files counted once."},
					"size":       dsschema.Int64Attribute{Computed: true, MarkdownDescription: "Their size in bytes."},
				},
			},
		},
	}
}

func (d *blobStoreDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m blobStoreModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := d.api.GetBlobStoreWithResponse(ctx, m.Organization.ValueString(), m.Name.ValueString())
	if !answered(&resp.Diagnostics, "read the blob store", got, err, http.StatusOK) {
		return
	}
	read := blobStoreResourceModel{Organization: m.Organization, Name: m.Name}
	if usage := read.fill(&resp.Diagnostics, *got.JSON200); usage != nil {
		m.Usage = &blobStoreUsageModel{BlobCount: types.Int64Value(usage.BlobCount), Size: types.Int64Value(usage.Size)}
	}
	m.File = read.File
	if read.S3 != nil {
		m.S3 = &read.S3.s3Model
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
