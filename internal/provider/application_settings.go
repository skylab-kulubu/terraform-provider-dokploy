package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// swarmField pairs a Swarm attribute that holds JSON with its API value.
type swarmField struct {
	name  string // Field name in the API.
	value *types.String
	api   json.RawMessage
}

func swarmFields(m *ApplicationResourceModel, app *client.Application) []swarmField {
	return []swarmField{
		{"healthCheckSwarm", &m.HealthCheckSwarm, app.HealthCheckSwarm},
		{"restartPolicySwarm", &m.RestartPolicySwarm, app.RestartPolicySwarm},
		{"placementSwarm", &m.PlacementSwarm, app.PlacementSwarm},
		{"updateConfigSwarm", &m.UpdateConfigSwarm, app.UpdateConfigSwarm},
		{"rollbackConfigSwarm", &m.RollbackConfigSwarm, app.RollbackConfigSwarm},
		{"modeSwarm", &m.ModeSwarm, app.ModeSwarm},
		{"labelsSwarm", &m.LabelsSwarm, app.LabelsSwarm},
		{"networkSwarm", &m.NetworkSwarm, app.NetworkSwarm},
		{"endpointSpecSwarm", &m.EndpointSpecSwarm, app.EndpointSpecSwarm},
	}
}

// applicationSettings holds, by API name, the attributes that are sent to application.update only when they change. The
// Swarm attributes that hold JSON are in swarmFields.
func applicationSettings(m *ApplicationResourceModel) map[string]attr.Value {
	return map[string]attr.Value{
		"args":                                  m.Args,
		"buildRegistryId":                       m.BuildRegistryId,
		"buildServerId":                         m.BuildServerId,
		"cleanCache":                            m.CleanCache,
		"dropBuildPath":                         m.DropBuildPath,
		"enabled":                               m.Enabled,
		"isPreviewDeploymentsActive":            m.IsPreviewDeploymentsActive,
		"previewBuildArgs":                      m.PreviewBuildArgs,
		"previewBuildSecrets":                   m.PreviewBuildSecrets,
		"previewCertificateType":                m.PreviewCertificateType,
		"previewCustomCertResolver":             m.PreviewCustomCertResolver,
		"previewEnv":                            m.PreviewEnv,
		"previewHttps":                          m.PreviewHttps,
		"previewLabels":                         m.PreviewLabels,
		"previewLimit":                          m.PreviewLimit,
		"previewPath":                           m.PreviewPath,
		"previewPort":                           m.PreviewPort,
		"previewRequireCollaboratorPermissions": m.PreviewRequireCollaboratorPermissions,
		"previewWildcard":                       m.PreviewWildcard,
		"registryId":                            m.RegistryId,
		"rollbackActive":                        m.RollbackActive,
		"rollbackRegistryId":                    m.RollbackRegistryId,
		"stopGracePeriodSwarm":                  m.StopGracePeriodSwarm,
		"subtitle":                              m.Subtitle,
		"title":                                 m.Title,
		"watchPaths":                            m.WatchPaths,
	}
}

// changedApplicationSettings is what to send for the plan: every known value that differs from prior. Values that did
// not change stay out, so an update never writes back a default the state holds for something Dokploy left empty.
func changedApplicationSettings(plan, prior *ApplicationResourceModel) (map[string]any, error) {
	out := map[string]any{}
	before := applicationSettings(prior)
	for name, v := range applicationSettings(plan) {
		if v.IsNull() || v.IsUnknown() || v.Equal(before[name]) {
			continue
		}
		switch v := v.(type) {
		case types.String:
			out[name] = v.ValueString()
		case types.Bool:
			out[name] = v.ValueBool()
		case types.Int64:
			out[name] = v.ValueInt64()
		case types.List:
			list := []string{}
			if diags := v.ElementsAs(context.Background(), &list, false); diags.HasError() {
				return nil, fmt.Errorf("invalid %s", name)
			}
			out[name] = list
		default:
			return nil, fmt.Errorf("%s: no way to send %T", name, v)
		}
	}
	empty := &client.Application{}
	old := swarmFields(prior, empty)
	for i, f := range swarmFields(plan, empty) {
		if !f.value.IsNull() && !f.value.IsUnknown() && !f.value.Equal(*old[i].value) {
			out[f.name] = json.RawMessage(f.value.ValueString())
		}
	}
	return out, nil
}
