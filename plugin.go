package main

import (
	"context"
	"fmt"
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

type pluginConfigurationResource struct {
	client *client
}

type pluginConfigurationModel struct {
	ID     types.String  `tfsdk:"id"`
	Name   types.String  `tfsdk:"name"`
	Values types.Dynamic `tfsdk:"values"`
}

type pluginInfo struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

func newPluginConfigurationResource() resource.Resource {
	return &pluginConfigurationResource{}
}

func (r *pluginConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_plugin_configuration"
}

func (r *pluginConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"id":     schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name":   schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"values": schema.DynamicAttribute{Required: true},
		},
	}
}

func (r *pluginConfigurationResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"id":     schema.StringAttribute{Computed: true},
					"name":   schema.StringAttribute{Required: true},
					"values": schema.StringAttribute{Required: true},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var prior struct {
					ID     types.String `tfsdk:"id"`
					Name   types.String `tfsdk:"name"`
					Values *string      `tfsdk:"values"`
				}
				resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
				if resp.Diagnostics.HasError() {
					return
				}
				values, err := dynamicFromJSONString(prior.Values)
				if err != nil {
					resp.Diagnostics.AddError("Upgrading Jellyfin plugin configuration state", err.Error())
					return
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, &pluginConfigurationModel{ID: prior.ID, Name: prior.Name, Values: values})...)
			},
		},
	}
}

func (r *pluginConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *pluginConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *pluginConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *pluginConfigurationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *pluginConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

func (r *pluginConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var model pluginConfigurationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := r.pluginID(ctx, model.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin plugin configuration", err.Error())
		return
	}
	var live map[string]any
	err = r.client.get(ctx, pluginConfigurationPath(id), nil, &live)
	if err == nil {
		model.Values, err = project(live, model.Values)
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin plugin configuration", err.Error())
		return
	}
	model.ID = types.StringValue(id)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *pluginConfigurationResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var model pluginConfigurationModel
	diags.Append(plan.Get(ctx, &model)...)
	if diags.HasError() {
		return
	}
	id, err := r.pluginID(ctx, model.Name.ValueString())
	var live map[string]any
	if err == nil {
		err = r.client.get(ctx, pluginConfigurationPath(id), nil, &live)
	}
	if err == nil {
		live, err = overlay(live, model.Values)
	}
	if err == nil {
		err = r.client.post(ctx, pluginConfigurationPath(id), nil, live, nil)
	}
	if err != nil {
		diags.AddError("Writing Jellyfin plugin configuration", err.Error())
		return
	}
	model.ID = types.StringValue(id)
	diags.Append(state.Set(ctx, &model)...)
}

func (r *pluginConfigurationResource) pluginID(ctx context.Context, name string) (string, error) {
	var plugins []pluginInfo
	if err := r.client.get(ctx, "/Plugins", nil, &plugins); err != nil {
		return "", err
	}
	for _, p := range plugins {
		if p.Name == name {
			return p.ID, nil
		}
	}
	return "", fmt.Errorf("plugin %q is not installed", name)
}

func pluginConfigurationPath(id string) string {
	return "/Plugins/" + url.PathEscape(id) + "/Configuration"
}
