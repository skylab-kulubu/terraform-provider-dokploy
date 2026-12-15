package provider

import (
	"context"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// knownString is nil for a null or unknown value.
func knownString(v types.String) *string {
	if v.IsUnknown() {
		return nil
	}
	return v.ValueStringPointer()
}

// knownBool is nil for a null or unknown value.
func knownBool(v types.Bool) *bool {
	if v.IsUnknown() {
		return nil
	}
	return v.ValueBoolPointer()
}

// domainSettingsFromPlan copies the known optional settings into d. Null and unknown ones stay nil and are not sent, so
// Dokploy keeps its own value.
func domainSettingsFromPlan(ctx context.Context, plan DomainResourceModel, d *client.Domain) diag.Diagnostics {
	d.InternalPath = knownString(plan.InternalPath)
	d.CustomEntrypoint = knownString(plan.CustomEntrypoint)
	d.CustomCertResolver = knownString(plan.CustomCertResolver)
	d.StripPath = knownBool(plan.StripPath)
	d.ForwardAuthEnabled = knownBool(plan.ForwardAuthEnabled)
	d.Enabled = knownBool(plan.Enabled)
	if plan.Middlewares.IsNull() || plan.Middlewares.IsUnknown() {
		return nil
	}
	d.Middlewares = []string{}
	return plan.Middlewares.ElementsAs(ctx, &d.Middlewares, false)
}

// readDomainSettings takes every optional setting from the API. A field the API does not return (an older Dokploy) is
// null; a configured empty string is kept, so it does not plan a change on every refresh.
func readDomainSettings(state *DomainResourceModel, d client.Domain) {
	str := func(prior types.String, api *string) types.String {
		if api != nil && *api != "" {
			return types.StringValue(*api)
		}
		if !prior.IsNull() && !prior.IsUnknown() && prior.ValueString() == "" {
			return prior
		}
		return types.StringNull()
	}
	state.DomainType = str(types.StringNull(), &d.DomainType)
	state.InternalPath = str(state.InternalPath, d.InternalPath)
	state.CustomEntrypoint = str(state.CustomEntrypoint, d.CustomEntrypoint)
	state.CustomCertResolver = str(state.CustomCertResolver, d.CustomCertResolver)
	state.StripPath = types.BoolPointerValue(d.StripPath)
	state.ForwardAuthEnabled = types.BoolPointerValue(d.ForwardAuthEnabled)
	state.Enabled = types.BoolPointerValue(d.Enabled)
	state.Middlewares = types.ListNull(types.StringType)
	if d.Middlewares != nil {
		elems := make([]attr.Value, 0, len(d.Middlewares))
		for _, m := range d.Middlewares {
			elems = append(elems, types.StringValue(m))
		}
		state.Middlewares = types.ListValueMust(types.StringType, elems)
	}
}

// resolveUnknownDomainSettings fills the settings the plan left unknown from the API and keeps the planned ones.
func resolveUnknownDomainSettings(plan *DomainResourceModel, d client.Domain) {
	api := DomainResourceModel{}
	readDomainSettings(&api, d)
	for _, f := range []struct{ plan, api *types.String }{
		{&plan.DomainType, &api.DomainType}, {&plan.InternalPath, &api.InternalPath},
		{&plan.CustomEntrypoint, &api.CustomEntrypoint}, {&plan.CustomCertResolver, &api.CustomCertResolver},
	} {
		if f.plan.IsUnknown() {
			*f.plan = *f.api
		}
	}
	for _, f := range []struct{ plan, api *types.Bool }{
		{&plan.StripPath, &api.StripPath}, {&plan.ForwardAuthEnabled, &api.ForwardAuthEnabled}, {&plan.Enabled, &api.Enabled},
	} {
		if f.plan.IsUnknown() {
			*f.plan = *f.api
		}
	}
	if plan.Middlewares.IsUnknown() {
		plan.Middlewares = api.Middlewares
	}
}
