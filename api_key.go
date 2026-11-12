package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type apiKeyResource struct {
	client *client
}

type apiKeyModel struct {
	ID    types.String `tfsdk:"id"`
	App   types.String `tfsdk:"app"`
	Token types.String `tfsdk:"token"`
}

type authenticationInfo struct {
	AccessToken string `json:"AccessToken"`
	AppName     string `json:"AppName"`
}

func newAPIKeyResource() resource.Resource {
	return &apiKeyResource{}
}

func (r *apiKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (r *apiKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id":    schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"app":   schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"token": schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep},
		},
	}
}

func (r *apiKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *apiKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apiKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	before, err := r.list(ctx)
	if err == nil {
		err = r.client.post(ctx, "/Auth/Keys", url.Values{"app": {plan.App.ValueString()}}, nil, nil)
	}
	var after []authenticationInfo
	if err == nil {
		after, err = r.list(ctx)
	}
	if err != nil {
		resp.Diagnostics.AddError("Creating Jellyfin API key", err.Error())
		return
	}
	i := slices.IndexFunc(after, func(k authenticationInfo) bool {
		return k.AppName == plan.App.ValueString() && !slices.ContainsFunc(before, func(b authenticationInfo) bool { return b.AccessToken == k.AccessToken })
	})
	if i < 0 {
		resp.Diagnostics.AddError("Creating Jellyfin API key", fmt.Sprintf("no new key for app %q after create", plan.App.ValueString()))
		return
	}
	plan.ID = types.StringValue(tokenID(after[i].AccessToken))
	plan.Token = types.StringValue(after[i].AccessToken)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *apiKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state apiKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keys, err := r.list(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin API key", err.Error())
		return
	}
	i := slices.IndexFunc(keys, func(k authenticationInfo) bool { return tokenID(k.AccessToken) == state.ID.ValueString() })
	if i < 0 {
		resp.State.RemoveResource(ctx)
		return
	}
	state.App = types.StringValue(keys[i].AppName)
	state.Token = types.StringValue(keys[i].AccessToken)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *apiKeyResource) Update(_ context.Context, _ resource.UpdateRequest, _ *resource.UpdateResponse) {
}

func (r *apiKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state apiKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.delete(ctx, "/Auth/Keys/"+url.PathEscape(state.Token.ValueString()), nil)
	if err != nil && !errors.Is(err, errNotFound) {
		resp.Diagnostics.AddError("Deleting Jellyfin API key", err.Error())
	}
}

func (r *apiKeyResource) list(ctx context.Context) ([]authenticationInfo, error) {
	var out struct {
		Items []authenticationInfo `json:"Items"`
	}
	err := r.client.get(ctx, "/Auth/Keys", nil, &out)
	return out.Items, err
}

func tokenID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:8])
}
