package main

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type configurationResource struct {
	client *client
}

type configurationModel struct {
	ID     types.String  `tfsdk:"id"`
	Key    types.String  `tfsdk:"key"`
	Values types.Dynamic `tfsdk:"values"`
}

func newConfigurationResource() resource.Resource {
	return &configurationResource{}
}

func (r *configurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_configuration"
}

func (r *configurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"id":     schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"key":    schema.StringAttribute{Optional: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"values": schema.DynamicAttribute{Required: true},
		},
	}
}

func (r *configurationResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"id":     schema.StringAttribute{Computed: true},
					"key":    schema.StringAttribute{Optional: true},
					"values": schema.StringAttribute{Required: true},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var prior struct {
					ID     types.String `tfsdk:"id"`
					Key    types.String `tfsdk:"key"`
					Values *string      `tfsdk:"values"`
				}
				resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
				if resp.Diagnostics.HasError() {
					return
				}
				values, err := dynamicFromJSONString(prior.Values)
				if err != nil {
					resp.Diagnostics.AddError("Upgrading Jellyfin configuration state", err.Error())
					return
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, &configurationModel{ID: prior.ID, Key: prior.Key, Values: values})...)
			},
		},
	}
}

func (r *configurationResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *configurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *configurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *configurationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *configurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	if req.ID != "system" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), req.ID)...)
	}
}

func (r *configurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var model configurationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var live map[string]any
	if err := r.client.get(ctx, configurationPath(model.Key), nil, &live); err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin configuration", err.Error())
		return
	}
	values, err := project(live, model.Values)
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin configuration", err.Error())
		return
	}
	model.Values = values
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *configurationResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var model configurationModel
	diags.Append(plan.Get(ctx, &model)...)
	if diags.HasError() {
		return
	}
	p := configurationPath(model.Key)
	var live map[string]any
	err := r.client.get(ctx, p, nil, &live)
	if err == nil {
		live, err = overlay(live, model.Values)
	}
	if err == nil {
		err = r.client.post(ctx, p, nil, live, nil)
	}
	if err != nil {
		diags.AddError("Writing Jellyfin configuration", err.Error())
		return
	}
	model.ID = types.StringValue("system")
	if !model.Key.IsNull() {
		model.ID = model.Key
	}
	diags.Append(state.Set(ctx, &model)...)
}

func configurationPath(key types.String) string {
	if key.IsNull() {
		return "/System/Configuration"
	}
	return "/System/Configuration/" + url.PathEscape(key.ValueString())
}
