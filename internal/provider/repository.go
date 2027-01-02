// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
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
	hosted = string(client.RepositoryTypeHosted)
	proxy  = string(client.RepositoryTypeProxy)
	group  = string(client.RepositoryTypeGroup)
)

// typeSettings are the settings that depend on the type of a repository, and the types having each.
var typeSettings = []struct {
	name     string
	types    []string
	required bool
}{
	{"blob_store", []string{hosted, proxy}, true},
	{"remote_url", []string{proxy}, true},
	{"remote_auth", []string{proxy}, false},
	{"metadata_max_age_seconds", []string{proxy}, false},
	{"not_found_cache_seconds", []string{proxy}, false},
	{"remote_certificate", []string{proxy}, false},
	{"cleanup_policies", []string{hosted, proxy}, false},
	{"max_upload_bytes", []string{hosted}, false},
	{"signing_key_wo", []string{hosted, group}, false},
	{"signing_key_wo_version", []string{hosted, group}, false},
	{"signing_algorithm", []string{hosted, group}, false},
	{"signing_key_transition_days", []string{hosted, group}, false},
	{"members", []string{group}, true},
}

// has reports whether a repository of the type kind has a setting.
func has(
	kind string,
	setting string,
) bool {
	for _, s := range typeSettings {
		if s.name == setting {
			return slices.Contains(s.types, kind)
		}
	}
	return false
}

// What a proxy does when its configuration does not say, as the API documents it.
const (
	defaultMetadataMaxAge = 86400
	defaultNotFoundCache  = 3600
)

const (
	repositoryNameText  = "The name of the repository."
	formatText          = "The format: `raw`, `maven2`, `npm`, `docker`, `pypi`, `helm`, `go`, `gitlfs`, `r`, `conda`, `composer`, `cargo`, `nuget`, `conan`, `rubygems`, `apt`, `yum`, `terraform`, `alpine`, `swift` or `huggingface`."
	repositoryTypeText  = "`hosted` holds what you publish, `proxy` caches a remote, `group` serves several repositories at one address."
	repositoryStoreText = "The name of the blob store holding the content, of the organization or shared by one above it."
	remoteURLText       = "The remote a proxy serves, over HTTP or HTTPS."
	metadataMaxAgeText  = "How long a proxy trusts a cached index before asking its remote again, in seconds."
	notFoundCacheText   = "How long a proxy remembers a path its remote lacks, in seconds; 0 asks every time."
	anonymousReadText   = "Clients without credentials may read the repository."
	cleanupText         = "The names of the cleanup policies of the organization that apply to the repository, each for its format or for every format."
	maxUploadText       = "The size in bytes an upload to a hosted repository may reach; the default of the format when 0."
	uploadLimitText     = "The size in bytes an upload to a hosted repository may reach in the end: `max_upload_bytes` or the default of the format, capped by the ceiling of the server."
	certificateText     = "The client certificate a proxy presents to its remote over TLS, and to no other host."
	subjectText         = "The subject of the certificate."
	notAfterText        = "When the certificate expires (RFC 3339)."
	certificateSumText  = "The SHA-256 of the certificate, in lowercase hex."
	signingKeysText     = "The keys a hosted repository or a group signs its indexes with, the current one first, for the formats that sign: `apt`, `yum`, `terraform` and `alpine`. Clients import them from `public.key` in the repository."
	fingerprintText     = "The OpenPGP fingerprint, in uppercase hex."
	retiresAtText       = "When a key being replaced stops signing (RFC 3339); null for the current key."
	membersText         = "The repositories of a group, of its format and organization, in the order they are tried."
	repositoryURLText   = "The path clients use, relative to the address of the server."
	replacesText        = " Changing it replaces the repository, **deleting its content**."
)

type repositoryModel struct {
	Organization          types.String `tfsdk:"organization"`
	Name                  types.String `tfsdk:"name"`
	Format                types.String `tfsdk:"format"`
	Type                  types.String `tfsdk:"type"`
	BlobStore             types.String `tfsdk:"blob_store"`
	RemoteURL             types.String `tfsdk:"remote_url"`
	MetadataMaxAgeSeconds types.Int64  `tfsdk:"metadata_max_age_seconds"`
	NotFoundCacheSeconds  types.Int64  `tfsdk:"not_found_cache_seconds"`
	AnonymousRead         types.Bool   `tfsdk:"anonymous_read"`
	CleanupPolicies       types.Set    `tfsdk:"cleanup_policies"`
	MaxUploadBytes        types.Int64  `tfsdk:"max_upload_bytes"`
	UploadLimitBytes      types.Int64  `tfsdk:"upload_limit_bytes"`
	SigningKeys           types.List   `tfsdk:"signing_keys"`
	Members               types.List   `tfsdk:"members"`
	URL                   types.String `tfsdk:"url"`
}

type remoteAuthModel struct {
	Type            types.String `tfsdk:"type"`
	Username        types.String `tfsdk:"username"`
	SecretWO        types.String `tfsdk:"secret_wo"`
	SecretWOVersion types.Int64  `tfsdk:"secret_wo_version"`
}

// certificateInfoModel is what the API answers of a client certificate.
type certificateInfoModel struct {
	Subject     types.String `tfsdk:"subject"`
	NotAfter    types.String `tfsdk:"not_after"`
	Fingerprint types.String `tfsdk:"fingerprint"`
}

type remoteCertificateModel struct {
	certificateInfoModel
	Certificate  types.String `tfsdk:"certificate"`
	PrivateKeyWO types.String `tfsdk:"private_key_wo"`
}

type signingKeyModel struct {
	Fingerprint types.String `tfsdk:"fingerprint"`
	RetiresAt   types.String `tfsdk:"retires_at"`
}

var signingKeyType = types.ObjectType{AttrTypes: map[string]attr.Type{"fingerprint": types.StringType, "retires_at": types.StringType}}

type repositoryUsageModel struct {
	AssetCount types.Int64 `tfsdk:"asset_count"`
	Size       types.Int64 `tfsdk:"size"`
}

type repositoryResourceModel struct {
	repositoryModel
	RemoteAuth               *remoteAuthModel        `tfsdk:"remote_auth"`
	RemoteCertificate        *remoteCertificateModel `tfsdk:"remote_certificate"`
	SigningKeyWO             types.String            `tfsdk:"signing_key_wo"`
	SigningKeyWOVersion      types.Int64             `tfsdk:"signing_key_wo_version"`
	SigningAlgorithm         types.String            `tfsdk:"signing_algorithm"`
	SigningKeyTransitionDays types.Int64             `tfsdk:"signing_key_transition_days"`
}

type repositoryDataSourceModel struct {
	repositoryModel
	RemoteAuthType    types.String          `tfsdk:"remote_auth_type"`
	RemoteCertificate *certificateInfoModel `tfsdk:"remote_certificate"`
	Usage             *repositoryUsageModel `tfsdk:"usage"`
}

// number is a setting of the API: null for a type of repository that has none, else zero when it is left out.
func number[T int | int64](
	applies bool,
	v *T,
) types.Int64 {
	switch {
	case !applies:
		return types.Int64Null()
	case v == nil:
		return types.Int64Value(0)
	default:
		return types.Int64Value(int64(*v))
	}
}

// whole is a number of the configuration as the API takes it, nil when there is none.
func whole(
	v types.Int64,
) *int {
	if v.IsNull() {
		return nil
	}
	n := int(v.ValueInt64())
	return &n
}

func (m *repositoryModel) fill(
	ctx context.Context,
	diags *diag.Diagnostics,
	r client.Repository,
) {
	m.Name = types.StringValue(r.Name)
	m.Format = types.StringValue(string(r.Format))
	m.Type = types.StringValue(string(r.Type))
	m.BlobStore = types.StringPointerValue(r.BlobStore)
	m.RemoteURL = types.StringPointerValue(r.RemoteUrl)
	m.MetadataMaxAgeSeconds = number(has(string(r.Type), "metadata_max_age_seconds"), r.MetadataMaxAgeSeconds)
	m.NotFoundCacheSeconds = number(has(string(r.Type), "not_found_cache_seconds"), r.NotFoundCacheSeconds)
	m.AnonymousRead = types.BoolValue(r.AnonymousRead)
	m.CleanupPolicies = nameSet(ctx, diags, m.CleanupPolicies, r.CleanupPolicies)
	m.MaxUploadBytes = number(has(string(r.Type), "max_upload_bytes"), r.MaxUploadBytes)
	m.UploadLimitBytes = types.Int64PointerValue(r.UploadLimitBytes)
	m.fillSigningKeys(ctx, diags, r.SigningKeys)
	m.Members = types.ListNull(types.StringType)
	if r.Members != nil {
		members, d := types.ListValueFrom(ctx, types.StringType, *r.Members)
		diags.Append(d...)
		m.Members = members
	}
	m.URL = types.StringValue(r.Url)
}

func (m *repositoryModel) fillSigningKeys(
	ctx context.Context,
	diags *diag.Diagnostics,
	keys *[]client.SigningKey,
) {
	m.SigningKeys = types.ListNull(signingKeyType)
	if keys == nil {
		return
	}
	models := make([]signingKeyModel, len(*keys))
	for i, key := range *keys {
		models[i] = signingKeyModel{Fingerprint: types.StringValue(key.Fingerprint), RetiresAt: instant(key.RetiresAt)}
	}
	list, d := types.ListValueFrom(ctx, signingKeyType, models)
	diags.Append(d...)
	m.SigningKeys = list
}

func certificateInfo(
	c client.RemoteCertificateInfo,
) certificateInfoModel {
	return certificateInfoModel{
		Subject:     types.StringValue(c.Subject),
		NotAfter:    instant(&c.NotAfter),
		Fingerprint: types.StringValue(c.Fingerprint),
	}
}

// fill keeps what the API does not answer: of the credentials, as long as their type is the one it answers; of the
// certificate, as long as its fingerprint is, or is not known yet.
func (m *repositoryResourceModel) fill(
	ctx context.Context,
	diags *diag.Diagnostics,
	r client.Repository,
) {
	m.repositoryModel.fill(ctx, diags, r)
	switch {
	case r.RemoteAuthType == nil:
		m.RemoteAuth = nil
	case m.RemoteAuth == nil || m.RemoteAuth.Type.ValueString() != string(*r.RemoteAuthType):
		m.RemoteAuth = &remoteAuthModel{Type: types.StringValue(string(*r.RemoteAuthType))}
	}
	if r.RemoteCertificate == nil {
		m.RemoteCertificate = nil
		return
	}
	presented := &remoteCertificateModel{certificateInfoModel: certificateInfo(*r.RemoteCertificate)}
	if sent := m.RemoteCertificate; sent != nil && (sent.Fingerprint.IsUnknown() || sent.Fingerprint.Equal(presented.Fingerprint)) {
		presented.Certificate = sent.Certificate
	}
	m.RemoteCertificate = presented
}

// setDefaults plans the settings config leaves out: Terraform would otherwise keep those of the state, so removing one
// from a configuration would change nothing.
func (m *repositoryModel) setDefaults(
	config repositoryModel,
) {
	if m.Type.IsUnknown() {
		return
	}
	for _, setting := range []struct {
		name       string
		planned    *types.Int64
		configured types.Int64
		value      int64
	}{
		{"metadata_max_age_seconds", &m.MetadataMaxAgeSeconds, config.MetadataMaxAgeSeconds, defaultMetadataMaxAge},
		{"not_found_cache_seconds", &m.NotFoundCacheSeconds, config.NotFoundCacheSeconds, defaultNotFoundCache},
		{"max_upload_bytes", &m.MaxUploadBytes, config.MaxUploadBytes, 0},
	} {
		if setting.configured.IsNull() {
			*setting.planned = number(has(m.Type.ValueString(), setting.name), &setting.value)
		}
	}
}

// replaces reports whether m is another repository than state, which a plan replaces.
func (m *repositoryModel) replaces(
	state repositoryModel,
) bool {
	return !m.Organization.Equal(state.Organization) || !m.Name.Equal(state.Name) || !m.Format.Equal(state.Format) || !m.Type.Equal(state.Type)
}

// refuseMove adds to diags the change of the blob store of a repository; one not known yet is checked again when the
// change is applied.
func (m *repositoryModel) refuseMove(
	diags *diag.Diagnostics,
	state repositoryModel,
) {
	if m.BlobStore.IsUnknown() || m.BlobStore.Equal(state.BlobStore) {
		return
	}
	diags.AddAttributeError(path.Root("blob_store"), "Alvenia cannot move a repository to another blob store", fmt.Sprintf("The content of the repository is in %q. Declare another repository, under another name, in the new blob store.", state.BlobStore.ValueString()))
}

// renewsSigningKey reports whether m gives the repository of state a new signing key: its version says so, as it does for
// a secret.
func (m *repositoryResourceModel) renewsSigningKey(
	state repositoryResourceModel,
) bool {
	return !m.SigningKeyWOVersion.IsNull() && !m.SigningKeyWOVersion.Equal(state.SigningKeyWOVersion)
}

// refuseUnusedAlgorithm adds to diags an algorithm that no new key applies: the state would name one the current key may
// not have. An algorithm not known yet is checked again when the change is applied.
func (m *repositoryResourceModel) refuseUnusedAlgorithm(
	diags *diag.Diagnostics,
	state repositoryResourceModel,
) {
	if m.SigningAlgorithm.IsNull() || m.SigningAlgorithm.IsUnknown() || m.SigningAlgorithm.Equal(state.SigningAlgorithm) || m.renewsSigningKey(state) {
		return
	}
	diags.AddAttributeError(path.Root("signing_algorithm"), "The algorithm is the one of a new signing key", "Change signing_key_wo_version too, which replaces the key of the repository, or leave signing_algorithm out to keep the current key.")
}

// credentials is how the API takes those of m, secret coming from the configuration, its only place.
func (m *remoteAuthModel) credentials(
	secret types.String,
) *client.RemoteAuth {
	auth := &client.RemoteAuth{Type: client.RemoteAuthType(m.Type.ValueString()), Username: m.Username.ValueStringPointer()}
	if auth.Type == client.RemoteAuthTypeBearer {
		auth.Token = secret.ValueStringPointer()
	} else {
		auth.Password = secret.ValueStringPointer()
	}
	return auth
}

type repositoryResource struct {
	apiResource
}

var (
	_ resource.ResourceWithConfigValidators = &repositoryResource{}
	_ resource.ResourceWithImportState      = &repositoryResource{}
	_ resource.ResourceWithModifyPlan       = &repositoryResource{}
	_ resource.ResourceWithValidateConfig   = &repositoryResource{}
)

func newRepositoryResource() resource.Resource {
	return &repositoryResource{}
}

func (r *repositoryResource) Metadata(
	_ context.Context,
	_ resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = "alvenia_repository"
}

func (r *repositoryResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A repository of an organization: hosted, proxy or group. **Deleting it deletes its content**: `lifecycle { prevent_destroy = true }` protects one that matters.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: organizationText + replacesText,
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: repositoryNameText + replacesText,
				PlanModifiers:       replace,
			},
			"format": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: formatText + replacesText,
				Validators:          []validator.String{formatValidator{}},
				PlanModifiers:       replace,
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: repositoryTypeText + replacesText,
				Validators:          []validator.String{stringvalidator.OneOf(hosted, proxy, group)},
				PlanModifiers:       replace,
			},
			"blob_store": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: repositoryStoreText + " Required for a hosted repository and a proxy. Alvenia cannot move a repository: a plan changing it is refused.",
			},
			"remote_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: remoteURLText + " Required for a proxy.",
			},
			"remote_auth": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "The credentials a proxy sends its remote, and no other host.",
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "`basic` or `bearer`.",
						Validators:          []validator.String{stringvalidator.OneOf(string(client.RemoteAuthTypeBasic), string(client.RemoteAuthTypeBearer))},
					},
					"username": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "The user name, for `basic`. Alvenia never answers it: a change made elsewhere is not seen.",
					},
					"secret_wo": schema.StringAttribute{
						Required:            true,
						Sensitive:           true,
						WriteOnly:           true,
						MarkdownDescription: "The password for `basic`, the token for `bearer`, never stored in the state nor in the plan. A later change is sent when `secret_wo_version` changes.",
					},
					"secret_wo_version": schema.Int64Attribute{
						Optional:            true,
						MarkdownDescription: "To change with `secret_wo`: Terraform cannot tell by itself that a value it does not store changed.",
					},
				},
			},
			"remote_certificate": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: certificateText,
				Attributes: map[string]schema.Attribute{
					"certificate": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "The PEM chain, the certificate of the proxy first. Alvenia answers its fingerprint only: one changed elsewhere is planned again.",
					},
					"private_key_wo": schema.StringAttribute{
						Required:            true,
						Sensitive:           true,
						WriteOnly:           true,
						MarkdownDescription: "The unencrypted PEM private key of the certificate, never stored in the state nor in the plan. It is sent when `certificate` changes, a new key needing a new certificate.",
					},
					"subject":     schema.StringAttribute{Computed: true, MarkdownDescription: subjectText},
					"not_after":   schema.StringAttribute{Computed: true, MarkdownDescription: notAfterText},
					"fingerprint": schema.StringAttribute{Computed: true, MarkdownDescription: certificateSumText},
				},
			},
			"metadata_max_age_seconds": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: metadataMaxAgeText + " A day (86400) by default, a year at most.",
			},
			"not_found_cache_seconds": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: notFoundCacheText + " An hour (3600) by default, a year at most.",
			},
			"anonymous_read": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: anonymousReadText + " `false` by default.",
			},
			"cleanup_policies": schema.SetAttribute{
				Optional:            true,
				ElementType:         types.StringType,
				MarkdownDescription: cleanupText + " Nothing is cleaned when left out; a group has none.",
			},
			"max_upload_bytes": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: maxUploadText + " 0 by default.",
			},
			"upload_limit_bytes": schema.Int64Attribute{Computed: true, MarkdownDescription: uploadLimitText},
			"signing_key_wo": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				WriteOnly:           true,
				MarkdownDescription: "The armored OpenPGP private key, without a passphrase, a hosted repository or a group signs its indexes with, never stored in the state nor in the plan. Alvenia generates one when left out. A later change is sent when `signing_key_wo_version` changes.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"signing_key_wo_version": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "To change to replace the signing key, by `signing_key_wo` or, when it is left out, by one Alvenia generates. Setting it on an existing repository, an imported one included, replaces its key too. **Clients must then import the new key.**",
			},
			"signing_algorithm": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The algorithm of a key Alvenia generates, `ed25519` or `rsa4096`; the first its clients verify when left out. It changes with `signing_key_wo_version` only.",
				Validators:          []validator.String{stringvalidator.OneOf(string(client.Ed25519), string(client.Rsa4096))},
			},
			"signing_key_transition_days": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "How many days a replaced key signs on, so that clients can import the new one, 365 at most. Left out or 0, as after a leak, every older key is dropped at once.",
			},
			"signing_keys": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: signingKeysText,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"fingerprint": schema.StringAttribute{Computed: true, MarkdownDescription: fingerprintText},
					"retires_at":  schema.StringAttribute{Computed: true, MarkdownDescription: retiresAtText},
				}},
			},
			"members": schema.ListAttribute{
				Optional:            true,
				ElementType:         types.StringType,
				MarkdownDescription: membersText + " Required for a group.",
				Validators:          []validator.List{listvalidator.UniqueValues()},
			},
			"url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: repositoryURLText,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *repositoryResource) ConfigValidators(
	_ context.Context,
) []resource.ConfigValidator {
	return []resource.ConfigValidator{resourcevalidator.Conflicting(path.MatchRoot("signing_key_wo"), path.MatchRoot("signing_algorithm"))}
}

// formatValidator checks a format against those of the API the client was generated from.
type formatValidator struct{}

func (formatValidator) Description(
	context.Context,
) string {
	return "must be a format Alvenia knows"
}

func (v formatValidator) MarkdownDescription(
	ctx context.Context,
) string {
	return v.Description(ctx)
}

func (v formatValidator) ValidateString(
	ctx context.Context,
	req validator.StringRequest,
	resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || client.Format(req.ConfigValue.ValueString()).Valid() {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Unknown repository format", fmt.Sprintf("%s %s.", req.ConfigValue, v.Description(ctx)))
}

// ValidateConfig checks each setting against the type of the repository: the provider never sends one the type has no
// use for, which would otherwise be lost without a word.
func (r *repositoryResource) ValidateConfig(
	ctx context.Context,
	req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse,
) {
	var kind types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("type"), &kind)...)
	if resp.Diagnostics.HasError() || kind.IsNull() || kind.IsUnknown() {
		return
	}
	for _, setting := range typeSettings {
		at := path.Root(setting.name)
		var value attr.Value
		read := req.Config.GetAttribute(ctx, at, &value)
		resp.Diagnostics.Append(read...)
		if read.HasError() {
			return
		}
		takes := slices.Contains(setting.types, kind.ValueString())
		switch {
		case takes && setting.required && value.IsNull():
			resp.Diagnostics.AddAttributeError(at, "Missing setting", fmt.Sprintf("A %s repository needs %s.", kind.ValueString(), setting.name))
		case !takes && !value.IsNull():
			resp.Diagnostics.AddAttributeError(at, "Setting of another repository type", fmt.Sprintf("A %s repository has no %s: only %s.", kind.ValueString(), setting.name, strings.Join(setting.types, " and ")))
		}
	}
}

func (r *repositoryResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, config repositoryResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.setDefaults(config.repositoryModel)
	if !req.State.Raw.IsNull() {
		var state repositoryResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		plan.compare(&resp.Diagnostics, state)
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
}

// compare adds to diags what a plan may not change in the repository of state, and what its clients must know of.
func (m *repositoryResourceModel) compare(
	diags *diag.Diagnostics,
	state repositoryResourceModel,
) {
	if m.replaces(state.repositoryModel) {
		return
	}
	m.refuseMove(diags, state.repositoryModel)
	m.refuseUnusedAlgorithm(diags, state)
	if m.renewsSigningKey(state) {
		diags.AddAttributeWarning(path.Root("signing_key_wo_version"), "The signing key of the repository is replaced", "Its clients must import the new one, from public.key in the repository.")
	}
	// A limit removed from the configuration is planned after Terraform decided which computed values may change.
	if !m.MaxUploadBytes.Equal(state.MaxUploadBytes) {
		m.UploadLimitBytes = types.Int64Unknown()
	}
}

func (r *repositoryResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan, config repositoryResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Again, for a type that was not known when planning.
	plan.setDefaults(config.repositoryModel)
	body, err := plan.creation(ctx, &resp.Diagnostics, config)
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the repository", err.Error())
	}
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateRepositoryWithResponse(ctx, plan.Organization.ValueString(), body)
	if !answered(&resp.Diagnostics, "create the repository", created, err, http.StatusCreated) {
		return
	}
	plan.fill(ctx, &resp.Diagnostics, *created.JSON201)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// creation is the request creating m, whose secret is in config.
func (m *repositoryResourceModel) creation(
	ctx context.Context,
	diags *diag.Diagnostics,
	config repositoryResourceModel,
) (client.RepositoryCreate, error) {
	var body client.RepositoryCreate
	name, format := m.Name.ValueString(), client.Format(m.Format.ValueString())
	switch m.Type.ValueString() {
	case hosted:
		return body, body.FromHostedRepositoryCreate(client.HostedRepositoryCreate{
			Name:             name,
			Format:           format,
			Type:             client.HostedRepositoryCreateTypeHosted,
			BlobStore:        m.BlobStore.ValueString(),
			AnonymousRead:    m.AnonymousRead.ValueBoolPointer(),
			CleanupPolicies:  namesIn(ctx, diags, m.CleanupPolicies),
			MaxUploadBytes:   m.MaxUploadBytes.ValueInt64Pointer(),
			SigningKey:       config.SigningKeyWO.ValueStringPointer(),
			SigningAlgorithm: m.algorithm(),
		})
	case proxy:
		request := client.ProxyRepositoryCreate{
			Name:                  name,
			Format:                format,
			Type:                  client.ProxyRepositoryCreateTypeProxy,
			BlobStore:             m.BlobStore.ValueString(),
			RemoteUrl:             m.RemoteURL.ValueString(),
			MetadataMaxAgeSeconds: whole(m.MetadataMaxAgeSeconds),
			NotFoundCacheSeconds:  whole(m.NotFoundCacheSeconds),
			AnonymousRead:         m.AnonymousRead.ValueBoolPointer(),
			CleanupPolicies:       namesIn(ctx, diags, m.CleanupPolicies),
		}
		if m.RemoteAuth != nil {
			request.RemoteAuth = m.RemoteAuth.credentials(config.RemoteAuth.SecretWO)
		}
		if m.RemoteCertificate != nil {
			request.RemoteCertificate = m.RemoteCertificate.pair(config.RemoteCertificate.PrivateKeyWO)
		}
		return body, body.FromProxyRepositoryCreate(request)
	default:
		return body, body.FromGroupRepositoryCreate(client.GroupRepositoryCreate{
			Name:             name,
			Format:           format,
			Type:             client.GroupRepositoryCreateTypeGroup,
			AnonymousRead:    m.AnonymousRead.ValueBoolPointer(),
			Members:          m.memberNames(ctx, diags),
			SigningKey:       config.SigningKeyWO.ValueStringPointer(),
			SigningAlgorithm: m.algorithm(),
		})
	}
}

// algorithm is the one of the key to generate, nil to let Alvenia choose it.
func (m *repositoryResourceModel) algorithm() *client.SigningAlgorithm {
	return (*client.SigningAlgorithm)(m.SigningAlgorithm.ValueStringPointer())
}

// pair is how the API takes the certificate of m, key coming from the configuration, its only place.
func (m *remoteCertificateModel) pair(
	key types.String,
) *client.RemoteCertificate {
	return &client.RemoteCertificate{Certificate: m.Certificate.ValueStringPointer(), PrivateKey: key.ValueStringPointer()}
}

// memberNames are the members of a group, never nil: the API refuses null where a group has none.
func (m *repositoryModel) memberNames(
	ctx context.Context,
	diags *diag.Diagnostics,
) []string {
	names := []string{}
	diags.Append(m.Members.ElementsAs(ctx, &names, false)...)
	return names
}

func (r *repositoryResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state repositoryResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.GetRepositoryWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if gone(got, err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if !answered(&resp.Diagnostics, "read the repository", got, err, http.StatusOK) {
		return
	}
	state.fill(ctx, &resp.Diagnostics, *got.JSON200)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *repositoryResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan, state, config repositoryResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.refuseMove(&resp.Diagnostics, state.repositoryModel)
	plan.refuseUnusedAlgorithm(&resp.Diagnostics, state)
	body, err := plan.change(ctx, &resp.Diagnostics, state, config)
	if err != nil {
		resp.Diagnostics.AddError("Cannot update the repository", err.Error())
	}
	members := plan.memberNames(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	org, name := plan.Organization.ValueString(), plan.Name.ValueString()
	updated, err := r.api.UpdateRepositoryWithResponse(ctx, org, name, body)
	if !answered(&resp.Diagnostics, "update the repository", updated, err, http.StatusOK) {
		return
	}
	current := updated.JSON200
	if !plan.Members.Equal(state.Members) {
		set, err := r.api.SetGroupMembersWithResponse(ctx, org, name, client.GroupMembers{Members: members})
		if !answered(&resp.Diagnostics, "set the members of the group", set, err, http.StatusOK) {
			return
		}
		current = set.JSON200
	}
	if plan.renewsSigningKey(state) {
		added, err := r.api.AddSigningKeyWithResponse(ctx, org, name, client.SigningKeyChange{
			SigningKey:       config.SigningKeyWO.ValueStringPointer(),
			SigningAlgorithm: plan.algorithm(),
			TransitionDays:   whole(plan.SigningKeyTransitionDays),
		})
		if !answered(&resp.Diagnostics, "replace the signing key", added, err, http.StatusCreated) {
			return
		}
		current.SigningKeys = added.JSON201
	}
	plan.fill(ctx, &resp.Diagnostics, *current)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// change is the request taking the settings of state to m; credentials and a certificate that stay the same are left
// out, which keeps them.
func (m *repositoryResourceModel) change(
	ctx context.Context,
	diags *diag.Diagnostics,
	state repositoryResourceModel,
	config repositoryResourceModel,
) (client.RepositoryUpdate, error) {
	var body client.RepositoryUpdate
	switch m.Type.ValueString() {
	case hosted:
		return body, body.FromHostedRepositoryUpdate(client.HostedRepositoryUpdate{
			Type:            client.HostedRepositoryUpdateTypeHosted,
			AnonymousRead:   m.AnonymousRead.ValueBoolPointer(),
			CleanupPolicies: namesIn(ctx, diags, m.CleanupPolicies),
			MaxUploadBytes:  m.MaxUploadBytes.ValueInt64Pointer(),
		})
	case proxy:
		request := client.ProxyRepositoryUpdate{
			Type:                  client.ProxyRepositoryUpdateTypeProxy,
			RemoteUrl:             m.RemoteURL.ValueString(),
			MetadataMaxAgeSeconds: whole(m.MetadataMaxAgeSeconds),
			NotFoundCacheSeconds:  whole(m.NotFoundCacheSeconds),
			AnonymousRead:         m.AnonymousRead.ValueBoolPointer(),
			CleanupPolicies:       namesIn(ctx, diags, m.CleanupPolicies),
		}
		switch {
		case m.RemoteAuth == nil && state.RemoteAuth != nil:
			request.RemoteAuth = &client.RemoteAuth{Type: client.RemoteAuthTypeNone}
		case m.RemoteAuth != nil && (state.RemoteAuth == nil || *m.RemoteAuth != *state.RemoteAuth):
			request.RemoteAuth = m.RemoteAuth.credentials(config.RemoteAuth.SecretWO)
		}
		switch {
		case m.RemoteCertificate == nil && state.RemoteCertificate != nil:
			removed := true
			request.RemoteCertificate = &client.RemoteCertificate{Remove: &removed}
		case m.RemoteCertificate != nil && (state.RemoteCertificate == nil || !m.RemoteCertificate.Certificate.Equal(state.RemoteCertificate.Certificate)):
			request.RemoteCertificate = m.RemoteCertificate.pair(config.RemoteCertificate.PrivateKeyWO)
		}
		return body, body.FromProxyRepositoryUpdate(request)
	default:
		return body, body.FromGroupRepositoryUpdate(client.GroupRepositoryUpdate{
			Type:          client.GroupRepositoryUpdateTypeGroup,
			AnonymousRead: m.AnonymousRead.ValueBoolPointer(),
		})
	}
}

func (r *repositoryResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state repositoryResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleted, err := r.api.DeleteRepositoryWithResponse(ctx, state.Organization.ValueString(), state.Name.ValueString())
	if !gone(deleted, err) {
		answered(&resp.Diagnostics, "delete the repository", deleted, err, http.StatusNoContent)
	}
}

func (r *repositoryResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	importParts(ctx, req, resp, "organization", "name")
}

type repositoryDataSource struct {
	apiDataSource
}

func newRepositoryDataSource() datasource.DataSource {
	return &repositoryDataSource{}
}

func (d *repositoryDataSource) Metadata(
	_ context.Context,
	_ datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = "alvenia_repository"
}

func (d *repositoryDataSource) Schema(
	_ context.Context,
	_ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Reads a repository of an organization. A setting its type has no use for is null.",
		Attributes: map[string]dsschema.Attribute{
			"organization":     dsschema.StringAttribute{Required: true, MarkdownDescription: organizationText},
			"name":             dsschema.StringAttribute{Required: true, MarkdownDescription: repositoryNameText},
			"format":           dsschema.StringAttribute{Computed: true, MarkdownDescription: formatText},
			"type":             dsschema.StringAttribute{Computed: true, MarkdownDescription: repositoryTypeText},
			"blob_store":       dsschema.StringAttribute{Computed: true, MarkdownDescription: repositoryStoreText},
			"remote_url":       dsschema.StringAttribute{Computed: true, MarkdownDescription: remoteURLText},
			"remote_auth_type": dsschema.StringAttribute{Computed: true, MarkdownDescription: "The type of the credentials a proxy sends its remote, `basic` or `bearer`; null when it sends none."},
			"remote_certificate": dsschema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: certificateText + " Null when it presents none.",
				Attributes: map[string]dsschema.Attribute{
					"subject":     dsschema.StringAttribute{Computed: true, MarkdownDescription: subjectText},
					"not_after":   dsschema.StringAttribute{Computed: true, MarkdownDescription: notAfterText},
					"fingerprint": dsschema.StringAttribute{Computed: true, MarkdownDescription: certificateSumText},
				},
			},
			"metadata_max_age_seconds": dsschema.Int64Attribute{Computed: true, MarkdownDescription: metadataMaxAgeText},
			"not_found_cache_seconds":  dsschema.Int64Attribute{Computed: true, MarkdownDescription: notFoundCacheText},
			"anonymous_read":           dsschema.BoolAttribute{Computed: true, MarkdownDescription: anonymousReadText},
			"cleanup_policies":         dsschema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: cleanupText},
			"max_upload_bytes":         dsschema.Int64Attribute{Computed: true, MarkdownDescription: maxUploadText},
			"upload_limit_bytes":       dsschema.Int64Attribute{Computed: true, MarkdownDescription: uploadLimitText},
			"signing_keys": dsschema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: signingKeysText,
				NestedObject: dsschema.NestedAttributeObject{Attributes: map[string]dsschema.Attribute{
					"fingerprint": dsschema.StringAttribute{Computed: true, MarkdownDescription: fingerprintText},
					"retires_at":  dsschema.StringAttribute{Computed: true, MarkdownDescription: retiresAtText},
				}},
			},
			"usage": dsschema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "What the repository holds.",
				Attributes: map[string]dsschema.Attribute{
					"asset_count": dsschema.Int64Attribute{Computed: true, MarkdownDescription: "How many files."},
					"size":        dsschema.Int64Attribute{Computed: true, MarkdownDescription: "Their size in bytes, as clients see it."},
				},
			},
			"members": dsschema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: membersText},
			"url":     dsschema.StringAttribute{Computed: true, MarkdownDescription: repositoryURLText},
		},
	}
}

func (d *repositoryDataSource) Read(
	ctx context.Context,
	req datasource.ReadRequest,
	resp *datasource.ReadResponse,
) {
	var m repositoryDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := d.api.GetRepositoryWithResponse(ctx, m.Organization.ValueString(), m.Name.ValueString())
	if !answered(&resp.Diagnostics, "read the repository", got, err, http.StatusOK) {
		return
	}
	r := *got.JSON200
	if has(string(r.Type), "cleanup_policies") {
		// Empty rather than null, for the configurations that go through it.
		m.CleanupPolicies = types.SetValueMust(types.StringType, nil)
	}
	m.fill(ctx, &resp.Diagnostics, r)
	m.RemoteAuthType = optional(r.RemoteAuthType)
	if r.RemoteCertificate != nil {
		info := certificateInfo(*r.RemoteCertificate)
		m.RemoteCertificate = &info
	}
	if r.Usage != nil {
		m.Usage = &repositoryUsageModel{AssetCount: types.Int64Value(r.Usage.AssetCount), Size: types.Int64Value(r.Usage.Size)}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
