package provider

import (
	"context"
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
