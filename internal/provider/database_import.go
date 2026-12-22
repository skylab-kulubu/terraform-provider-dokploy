package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Dokploy builds a database app name from the given prefix and a random suffix of six letters or digits.
var appNameSuffix = regexp.MustCompile(`^(.+)-[A-Za-z0-9]{6}$`)

// appNamePrefix is the prefix Dokploy was given when it built appName ("cache-a1B2c3" → "cache"). A name without the
// suffix is its own prefix.
func appNamePrefix(appName string) string {
	if m := appNameSuffix.FindStringSubmatch(appName); m != nil {
		return m[1]
	}
	return appName
}

// prefixFitsAppName reports whether an existing app name can have been built from prefix: the name itself, or the prefix
// and Dokploy's suffix. Moving between two such prefixes changes nothing in Dokploy.
func prefixFitsAppName(prefix, appName string) bool {
	return prefix != "" && (prefix == appName || prefix == appNamePrefix(appName))
}

// databasePasswordFromAPI is the state value for database_password: the API value when it returns one. Otherwise a
// known value (configured, or from the prior state) is kept and an unknown one becomes null.
func databasePasswordFromAPI(current types.String, api string) types.String {
	if api != "" {
		return types.StringValue(api)
	}
	if current.IsUnknown() {
		return types.StringNull()
	}
	return current
}

// requirePasswordOnCreate reports a missing database_password when a database instance would be created.
func requirePasswordOnCreate(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, what string) {
	if req.Plan.Raw.IsNull() || !req.State.Raw.IsNull() {
		return
	}
	var pw types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("database_password"), &pw)...)
	if pw.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("database_password"), "Missing database password",
			"database_password is required when creating a "+what+".")
	}
}

// rejectPrefixChange reports a new app name prefix on an existing database instance, unless it also describes the
// existing app name. attribute holds the prefix; app_name is the full name Dokploy built, or what the prior state had.
func rejectPrefixChange(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, what, attribute string) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var planned, current, appName types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attribute), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(attribute), &current)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("app_name"), &appName)...)
	if resp.Diagnostics.HasError() || planned.IsUnknown() || planned.Equal(current) ||
		prefixFitsAppName(planned.ValueString(), appName.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root(attribute), attribute+" cannot be changed",
		fmt.Sprintf("The %s already exists as %q and Dokploy does not rename it from a prefix. Replacing it would delete its data, "+
			"so this provider does not plan a replacement. Keep %s = %q, or destroy this instance and create a new one explicitly.",
			what, appName.ValueString(), attribute, current.ValueString()))
}
