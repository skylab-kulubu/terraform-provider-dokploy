package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// DatabaseSettingsModel holds the attributes shared by the database resources (see client.DatabaseSettings). It is
// embedded in their models.
type DatabaseSettingsModel struct {
	Args                 types.List   `tfsdk:"args"`
	NetworkIds           types.List   `tfsdk:"network_ids"`
	DetachDokployNetwork types.Bool   `tfsdk:"detach_dokploy_network"`
	StopGracePeriodSwarm types.Int64  `tfsdk:"stop_grace_period_swarm"`
	HealthCheckSwarm     types.String `tfsdk:"health_check_swarm"`
	RestartPolicySwarm   types.String `tfsdk:"restart_policy_swarm"`
	PlacementSwarm       types.String `tfsdk:"placement_swarm"`
	UpdateConfigSwarm    types.String `tfsdk:"update_config_swarm"`
	RollbackConfigSwarm  types.String `tfsdk:"rollback_config_swarm"`
	ModeSwarm            types.String `tfsdk:"mode_swarm"`
	LabelsSwarm          types.String `tfsdk:"labels_swarm"`
	NetworkSwarm         types.String `tfsdk:"network_swarm"`
	EndpointSpecSwarm    types.String `tfsdk:"endpoint_spec_swarm"`
	UlimitsSwarm         types.String `tfsdk:"ulimits_swarm"`
}

// addDatabaseSettings adds the shared attributes to a database resource's schema.
func addDatabaseSettings(attributes map[string]schema.Attribute) {
	for name, description := range map[string]string{
		"health_check_swarm":    "Health check for Docker Swarm in JSON format.",
		"restart_policy_swarm":  "Restart policy for Docker Swarm in JSON format.",
		"placement_swarm":       "Placement constraints for Docker Swarm in JSON format.",
		"update_config_swarm":   "Update configuration for Docker Swarm in JSON format.",
		"rollback_config_swarm": "Rollback configuration for Docker Swarm in JSON format.",
		"mode_swarm":            "Service mode for Docker Swarm in JSON format.",
		"labels_swarm":          "Service labels for Docker Swarm in JSON format.",
		"network_swarm":         "Networks for Docker Swarm as a JSON array. While set, Dokploy ignores network_ids and detach_dokploy_network.",
		"endpoint_spec_swarm":   "Endpoint specification for Docker Swarm in JSON format.",
		"ulimits_swarm":         "Ulimits for Docker Swarm as a JSON array.",
	} {
		attributes[name] = schema.StringAttribute{
			Optional:      true,
			Computed:      true,
			Description:   description + " jsonencode(null) clears it. Read from Dokploy when not set.",
			Validators:    []validator.String{jsonValidator{}},
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	attributes["stop_grace_period_swarm"] = schema.Int64Attribute{
		Optional:      true,
		Computed:      true,
		Description:   "Stop grace period in nanoseconds for Docker Swarm. Read from Dokploy when not set.",
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
	}
	attributes["args"] = schema.ListAttribute{
		Optional:      true,
		Computed:      true,
		ElementType:   types.StringType,
		Description:   "Arguments of the container command. Read from Dokploy when not set.",
		PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
	}
	attributes["network_ids"] = schema.ListAttribute{
		Optional:      true,
		Computed:      true,
		ElementType:   types.StringType,
		Description:   "IDs of Dokploy networks (Networks page) the instance joins on deploy. Read from Dokploy when not set.",
		PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
	}
	attributes["detach_dokploy_network"] = schema.BoolAttribute{
		Optional:      true,
		Computed:      true,
		Description:   "Do not attach the instance to the default dokploy-network on deploy. Read from Dokploy when not set.",
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
}

// swarmJSON pairs every Swarm attribute that holds JSON with its API field.
func swarmJSON(m *DatabaseSettingsModel, s *client.DatabaseSettings) map[*types.String]*json.RawMessage {
	return map[*types.String]*json.RawMessage{
		&m.HealthCheckSwarm: &s.HealthCheckSwarm, &m.RestartPolicySwarm: &s.RestartPolicySwarm, &m.PlacementSwarm: &s.PlacementSwarm,
		&m.UpdateConfigSwarm: &s.UpdateConfigSwarm, &m.RollbackConfigSwarm: &s.RollbackConfigSwarm, &m.ModeSwarm: &s.ModeSwarm,
		&m.LabelsSwarm: &s.LabelsSwarm, &m.NetworkSwarm: &s.NetworkSwarm, &m.EndpointSpecSwarm: &s.EndpointSpecSwarm,
		&m.UlimitsSwarm: &s.UlimitsSwarm,
	}
}

// toAPI is the settings to send: the known values of the plan. Null and unknown ones stay nil and are not sent.
func (m DatabaseSettingsModel) toAPI(ctx context.Context) (client.DatabaseSettings, diag.Diagnostics) {
	var s client.DatabaseSettings
	var diags diag.Diagnostics
	for _, l := range []struct {
		from types.List
		to   *[]string
	}{{m.Args, &s.Args}, {m.NetworkIds, &s.NetworkIds}} {
		if !l.from.IsNull() && !l.from.IsUnknown() {
			*l.to = []string{}
			diags.Append(l.from.ElementsAs(ctx, l.to, false)...)
		}
	}
	if !m.DetachDokployNetwork.IsUnknown() {
		s.DetachDokployNetwork = m.DetachDokployNetwork.ValueBoolPointer()
	}
	if !m.StopGracePeriodSwarm.IsUnknown() {
		s.StopGracePeriodSwarm = m.StopGracePeriodSwarm.ValueInt64Pointer()
	}
	for from, to := range swarmJSON(&m, &s) {
		if !from.IsNull() && !from.IsUnknown() {
			*to = json.RawMessage(from.ValueString())
		}
	}
	return s, diags
}

// isConfigured reports whether the plan has a known value for any of the settings.
func (m DatabaseSettingsModel) isConfigured(ctx context.Context) bool {
	s, _ := m.toAPI(ctx)
	return !reflect.DeepEqual(s, client.DatabaseSettings{})
}

// fromAPI is the state for the API's settings. JSON that only differs in formatting from the prior value keeps the
// prior text, so a hand-written configuration does not plan a change.
func (m DatabaseSettingsModel) fromAPI(s client.DatabaseSettings) DatabaseSettingsModel {
	list := func(v []string) types.List {
		if v == nil {
			return types.ListNull(types.StringType)
		}
		elems := make([]attr.Value, 0, len(v))
		for _, e := range v {
			elems = append(elems, types.StringValue(e))
		}
		return types.ListValueMust(types.StringType, elems)
	}
	out := DatabaseSettingsModel{
		Args: list(s.Args), NetworkIds: list(s.NetworkIds),
		DetachDokployNetwork: types.BoolPointerValue(s.DetachDokployNetwork),
		StopGracePeriodSwarm: types.Int64PointerValue(s.StopGracePeriodSwarm),
	}
	prior := map[*json.RawMessage]types.String{}
	for v, raw := range swarmJSON(&m, &s) {
		prior[raw] = *v
	}
	for v, raw := range swarmJSON(&out, &s) {
		*v = jsonFromAPI(prior[raw], *raw)
	}
	return out
}

// resolveUnknown keeps the planned settings and takes those the plan left unknown from the API.
func (m DatabaseSettingsModel) resolveUnknown(s client.DatabaseSettings) DatabaseSettingsModel {
	api := m.fromAPI(s)
	if m.Args.IsUnknown() {
		m.Args = api.Args
	}
	if m.NetworkIds.IsUnknown() {
		m.NetworkIds = api.NetworkIds
	}
	if m.DetachDokployNetwork.IsUnknown() {
		m.DetachDokployNetwork = api.DetachDokployNetwork
	}
	if m.StopGracePeriodSwarm.IsUnknown() {
		m.StopGracePeriodSwarm = api.StopGracePeriodSwarm
	}
	resolved := map[*json.RawMessage]types.String{}
	for v, raw := range swarmJSON(&api, &s) {
		resolved[raw] = *v
	}
	for v, raw := range swarmJSON(&m, &s) {
		if v.IsUnknown() {
			*v = resolved[raw]
		}
	}
	return m
}

// decodeJSON decodes without losing large numbers. An empty text is JSON null.
func decodeJSON(b []byte) (any, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	err := d.Decode(&v)
	return v, err
}

// jsonFromAPI is the state value for a JSON setting: the prior text when it means the same, otherwise the API value in
// the compact form jsonencode writes, or null when Dokploy has none.
func jsonFromAPI(prior types.String, raw json.RawMessage) types.String {
	api, err := decodeJSON(raw)
	if err != nil {
		return types.StringNull()
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		if p, err := decodeJSON([]byte(prior.ValueString())); err == nil && reflect.DeepEqual(p, api) {
			return prior
		}
	}
	if api == nil {
		return types.StringNull()
	}
	b, err := json.Marshal(api)
	if err != nil {
		return types.StringNull()
	}
	return types.StringValue(string(b))
}

// jsonValidator accepts valid JSON only, so a typo fails the plan and not the apply.
type jsonValidator struct{}

func (jsonValidator) Description(context.Context) string { return "value must be valid JSON" }

func (v jsonValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v jsonValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !json.Valid([]byte(req.ConfigValue.ValueString())) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON", v.Description(ctx))
	}
}
