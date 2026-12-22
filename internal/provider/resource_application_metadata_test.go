package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestApplicationSchemaHasMetadataAndNetworks(t *testing.T) {
	resp := &resource.SchemaResponse{}
	(&ApplicationResource{}).Schema(context.Background(), resource.SchemaRequest{}, resp)
	for name, want := range map[string]struct{ optional, sensitive bool }{
		"network_ids":             {optional: true},
		"detach_dokploy_network":  {optional: true},
		"created_at":              {},
		"refresh_token":           {sensitive: true},
		"has_git_provider_access": {},
	} {
		a, ok := resp.Schema.Attributes[name]
		if !ok {
			t.Fatalf("%s: missing", name)
		}
		if !a.IsComputed() || a.IsOptional() != want.optional || a.IsSensitive() != want.sensitive {
			t.Errorf("%s: computed=%v optional=%v sensitive=%v", name, a.IsComputed(), a.IsOptional(), a.IsSensitive())
		}
	}
}

// application.one as Dokploy 0.30 returns it for these fields.
const applicationOneMetadata = `{
  "applicationId": "app-1", "name": "web", "environmentId": "env-1", "sourceType": "docker",
  "createdAt": "2026-01-01T00:00:00.000Z", "refreshToken": "webhook-token",
  "networkIds": ["net-a", "net-b"], "detachDokployNetwork": true,
  "hasGitProviderAccess": true, "unauthorizedProvider": null
}`

func TestReadApplicationIntoStateMetadataAndNetworks(t *testing.T) {
	var app client.Application
	if err := json.Unmarshal([]byte(applicationOneMetadata), &app); err != nil {
		t.Fatal(err)
	}
	state := ApplicationResourceModel{ID: types.StringValue("app-1")}
	readApplicationIntoState(&state, &app)

	wantIDs := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("net-a"), types.StringValue("net-b")})
	if !state.NetworkIds.Equal(wantIDs) {
		t.Errorf("network_ids = %v", state.NetworkIds)
	}
	if !state.DetachDokployNetwork.ValueBool() || state.CreatedAt.ValueString() != "2026-01-01T00:00:00.000Z" ||
		state.RefreshToken.ValueString() != "webhook-token" || !state.HasGitProviderAccess.ValueBool() {
		t.Errorf("metadata not read: detach=%v created=%v token-set=%v access=%v",
			state.DetachDokployNetwork, state.CreatedAt, !state.RefreshToken.IsNull(), state.HasGitProviderAccess)
	}

	// An application that joins no extra network has an empty list, not null; a Dokploy release without the
	// Networks feature returns no field and gives null.
	readApplicationIntoState(&state, &client.Application{NetworkIds: []string{}})
	if state.NetworkIds.IsNull() || len(state.NetworkIds.Elements()) != 0 {
		t.Errorf("want empty list, got %v", state.NetworkIds)
	}
	readApplicationIntoState(&state, &client.Application{})
	if !state.NetworkIds.IsNull() || !state.DetachDokployNetwork.IsNull() || !state.HasGitProviderAccess.IsNull() {
		t.Errorf("want null without the fields: ids=%v detach=%v access=%v", state.NetworkIds, state.DetachDokployNetwork, state.HasGitProviderAccess)
	}
}

func TestUpdatePlanFromApplicationResolvesMetadata(t *testing.T) {
	var app client.Application
	if err := json.Unmarshal([]byte(applicationOneMetadata), &app); err != nil {
		t.Fatal(err)
	}
	plan := ApplicationResourceModel{
		NetworkIds: types.ListUnknown(types.StringType), DetachDokployNetwork: types.BoolUnknown(),
		CreatedAt: types.StringUnknown(), RefreshToken: types.StringUnknown(), HasGitProviderAccess: types.BoolUnknown(),
	}
	updatePlanFromApplication(&plan, &app)
	if plan.NetworkIds.IsUnknown() || plan.DetachDokployNetwork.IsUnknown() || plan.CreatedAt.IsUnknown() ||
		plan.RefreshToken.IsUnknown() || plan.HasGitProviderAccess.IsUnknown() {
		t.Fatalf("unknown left in plan: %+v", plan)
	}
	if len(plan.NetworkIds.Elements()) != 2 || !plan.DetachDokployNetwork.ValueBool() {
		t.Errorf("networks not taken from the API: %v %v", plan.NetworkIds, plan.DetachDokployNetwork)
	}
}

func TestUpdateGeneralSettingsSendsNetworks(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/application.update":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			_, _ = w.Write([]byte("true"))
		case "/application.one":
			_, _ = w.Write([]byte(`{"applicationId":"app-1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	r := &ApplicationResource{client: client.NewDokployClient(srv.URL, "test")}

	plan := ApplicationResourceModel{
		Name:                 types.StringValue("web"),
		NetworkIds:           types.ListValueMust(types.StringType, []attr.Value{types.StringValue("net-a")}),
		DetachDokployNetwork: types.BoolValue(true),
	}
	if err := r.updateGeneralSettings("app-1", &plan, &ApplicationResourceModel{}); err != nil {
		t.Fatal(err)
	}
	ids, _ := body["networkIds"].([]any)
	if len(ids) != 1 || ids[0] != "net-a" || body["detachDokployNetwork"] != true {
		t.Fatalf("networks not sent: %v", body)
	}

	// Not configured and not known: not sent, so Dokploy keeps its values.
	body = nil
	plan = ApplicationResourceModel{Name: types.StringValue("web"), NetworkIds: types.ListUnknown(types.StringType), DetachDokployNetwork: types.BoolNull()}
	if err := r.updateGeneralSettings("app-1", &plan, &ApplicationResourceModel{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["networkIds"]; ok {
		t.Errorf("networkIds sent although unknown: %v", body)
	}
	if _, ok := body["detachDokployNetwork"]; ok {
		t.Errorf("detachDokployNetwork sent although null: %v", body)
	}

	// An empty list is sent: it removes the application from every extra network.
	body = nil
	plan = ApplicationResourceModel{Name: types.StringValue("web"), NetworkIds: types.ListValueMust(types.StringType, []attr.Value{})}
	if err := r.updateGeneralSettings("app-1", &plan, &ApplicationResourceModel{}); err != nil {
		t.Fatal(err)
	}
	if ids, ok := body["networkIds"].([]any); !ok || len(ids) != 0 {
		t.Errorf("empty networkIds not sent: %v", body)
	}
}
