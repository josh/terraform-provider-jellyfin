package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type userResource struct {
	client *client
}

type userModel struct {
	ID       types.String  `tfsdk:"id"`
	Name     types.String  `tfsdk:"name"`
	Password types.String  `tfsdk:"password"`
	Policy   types.Dynamic `tfsdk:"policy"`
}

type userDto struct {
	ID     string         `json:"Id"`
	Name   string         `json:"Name"`
	Policy map[string]any `json:"Policy"`
}

func newUserResource() resource.Resource {
	return &userResource{}
}

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"id":       schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name":     schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"password": schema.StringAttribute{Optional: true, Sensitive: true},
			"policy":   schema.DynamicAttribute{Optional: true},
		},
	}
}

func (r *userResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"id":       schema.StringAttribute{Computed: true},
					"name":     schema.StringAttribute{Required: true},
					"password": schema.StringAttribute{Optional: true, Sensitive: true},
					"policy":   schema.StringAttribute{Optional: true},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var prior struct {
					ID       types.String `tfsdk:"id"`
					Name     types.String `tfsdk:"name"`
					Password types.String `tfsdk:"password"`
					Policy   *string      `tfsdk:"policy"`
				}
				resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
				if resp.Diagnostics.HasError() {
					return
				}
				policy, err := dynamicFromJSONString(prior.Policy)
				if err != nil {
					resp.Diagnostics.AddError("Upgrading Jellyfin user state", err.Error())
					return
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, &userModel{ID: prior.ID, Name: prior.Name, Password: prior.Password, Policy: policy})...)
			},
		},
	}
}

func (r *userResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var user userDto
	err := r.client.post(ctx, "/Users/New", nil, map[string]any{"Name": plan.Name.ValueString(), "Password": plan.Password.ValueString()}, &user)
	if err == nil {
		err = r.applyPolicy(ctx, user, plan.Policy)
	}
	if err != nil {
		resp.Diagnostics.AddError("Creating Jellyfin user", err.Error())
		return
	}
	plan.ID = types.StringValue(user.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var user userDto
	err := r.client.get(ctx, "/Users/"+url.PathEscape(state.ID.ValueString()), nil, &user)
	if errors.Is(err, errNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err == nil {
		state.Policy, err = project(user.Policy, state.Policy)
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading Jellyfin user", err.Error())
		return
	}
	state.Name = types.StringValue(user.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var err error
	if !state.Password.IsNull() && !plan.Password.Equal(state.Password) {
		err = r.client.post(ctx, "/Users/Password", url.Values{"userId": {state.ID.ValueString()}}, map[string]any{"NewPw": plan.Password.ValueString(), "ResetPassword": false}, nil)
	}
	var user userDto
	if err == nil {
		err = r.client.get(ctx, "/Users/"+url.PathEscape(state.ID.ValueString()), nil, &user)
	}
	if err == nil {
		err = r.applyPolicy(ctx, user, plan.Policy)
	}
	if err != nil {
		resp.Diagnostics.AddError("Updating Jellyfin user", err.Error())
		return
	}
	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.delete(ctx, "/Users/"+url.PathEscape(state.ID.ValueString()), nil)
	if err != nil && !errors.Is(err, errNotFound) {
		resp.Diagnostics.AddError("Deleting Jellyfin user", err.Error())
	}
}

func (r *userResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var users []userDto
	if err := r.client.get(ctx, "/Users", nil, &users); err != nil {
		resp.Diagnostics.AddError("Importing Jellyfin user", err.Error())
		return
	}
	for _, u := range users {
		if u.Name == req.ID {
			resp.Diagnostics.Append(resp.State.Set(ctx, &userModel{
				ID:       types.StringValue(u.ID),
				Name:     types.StringValue(u.Name),
				Password: types.StringNull(),
				Policy:   types.DynamicNull(),
			})...)
			return
		}
	}
	resp.Diagnostics.AddError("Importing Jellyfin user", fmt.Sprintf("no user named %q", req.ID))
}

func (r *userResource) applyPolicy(ctx context.Context, user userDto, policy types.Dynamic) error {
	if policy.IsNull() {
		return nil
	}
	merged, err := overlay(user.Policy, policy)
	if err != nil {
		return err
	}
	return r.client.post(ctx, "/Users/"+url.PathEscape(user.ID)+"/Policy", nil, merged, nil)
}
