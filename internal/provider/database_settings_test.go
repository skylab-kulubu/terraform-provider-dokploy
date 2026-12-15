package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const databaseSettingsJSON = `{"args":["-c","max_connections=200"],"networkIds":["net-1"],"detachDokployNetwork":true,
	"stopGracePeriodSwarm":30000000000,"healthCheckSwarm":{"Test":["CMD-SHELL","pg_isready && true"],"Interval":10000000000},
	"updateConfigSwarm":{"Parallelism":1,"Order":"stop-first","MaxFailureRatio":0.1},"labelsSwarm":{"tier":"data"},
	"ulimitsSwarm":[{"Name":"nofile","Soft":1024,"Hard":65536}],"networkSwarm":null}`

func unknownDatabaseSettings() DatabaseSettingsModel {
	m := DatabaseSettingsModel{Args: types.ListUnknown(types.StringType), NetworkIds: types.ListUnknown(types.StringType),
		DetachDokployNetwork: types.BoolUnknown(), StopGracePeriodSwarm: types.Int64Unknown()}
	var s client.DatabaseSettings
	for v := range swarmJSON(&m, &s) {
		*v = types.StringUnknown()
	}
	return m
}

func databaseSettings(t *testing.T, s string) client.DatabaseSettings {
	t.Helper()
	var d client.DatabaseSettings
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDatabaseSettingsFromAPI(t *testing.T) {
	m := DatabaseSettingsModel{}.fromAPI(databaseSettings(t, databaseSettingsJSON))
	if len(m.Args.Elements()) != 2 || len(m.NetworkIds.Elements()) != 1 || !m.DetachDokployNetwork.ValueBool() || m.StopGracePeriodSwarm.ValueInt64() != 30000000000 {
		t.Errorf("settings not read: %+v", m)
	}
	// The compact form with sorted keys that jsonencode writes, so generated configuration plans no change.
	if got, want := m.UpdateConfigSwarm.ValueString(), `{"MaxFailureRatio":0.1,"Order":"stop-first","Parallelism":1}`; got != want {
		t.Errorf("update_config_swarm = %s, want %s", got, want)
	}
	if !m.NetworkSwarm.IsNull() || !m.ModeSwarm.IsNull() {
		t.Errorf("want null for null and missing settings: %v %v", m.NetworkSwarm, m.ModeSwarm)
	}

	// Formatting alone is not a difference; a changed value is.
	m.LabelsSwarm = types.StringValue(`{ "tier" : "data" }`)
	m.ModeSwarm = types.StringValue("null")
	again := m.fromAPI(databaseSettings(t, databaseSettingsJSON))
	if !again.LabelsSwarm.Equal(m.LabelsSwarm) || !again.ModeSwarm.Equal(m.ModeSwarm) {
		t.Errorf("configured text not kept: %v %v", again.LabelsSwarm, again.ModeSwarm)
	}
	if changed := m.fromAPI(databaseSettings(t, `{"labelsSwarm":{"tier":"cache"}}`)); changed.LabelsSwarm.ValueString() != `{"tier":"cache"}` {
		t.Errorf("change in Dokploy not read: %v", changed.LabelsSwarm)
	}
}

func TestDatabaseSettingsToAPISendsKnownValuesOnly(t *testing.T) {
	ctx := t.Context()
	if unknownDatabaseSettings().isConfigured(ctx) || (DatabaseSettingsModel{}).isConfigured(ctx) {
		t.Error("null and unknown settings are not configured")
	}

	bodies := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			bodies[r.URL.Path] = m
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := client.NewDokployClient(srv.URL, "test")

	m := unknownDatabaseSettings()
	m.NetworkIds = types.ListValueMust(types.StringType, []attr.Value{})
	m.DetachDokployNetwork = types.BoolValue(false)
	m.LabelsSwarm = types.StringValue(`{"tier":"data"}`)
	m.HealthCheckSwarm = types.StringValue("null")
	if !m.isConfigured(ctx) {
		t.Error("known settings are configured")
	}
	s, diags := m.toAPI(ctx)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if _, err := c.UpdatePostgres(client.Postgres{PostgresID: "p", DatabaseSettings: s}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateRedis(client.Redis{RedisID: "r", DatabaseSettings: s}); err != nil {
		t.Fatal(err)
	}
	for path, id := range map[string]string{"/postgres.update": "postgresId", "/redis.update": "redisId"} {
		got := bodies[path]
		delete(got, id)
		// Null clears a Swarm setting in Dokploy; an empty list leaves every extra network.
		want := map[string]any{"networkIds": []any{}, "detachDokployNetwork": false, "labelsSwarm": map[string]any{"tier": "data"}, "healthCheckSwarm": nil}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s payload = %v, want %v", path, got, want)
		}
	}
}

func TestDatabaseSettingsResolveUnknown(t *testing.T) {
	m := unknownDatabaseSettings()
	m.LabelsSwarm = types.StringValue(`{"tier":"planned"}`)
	m = m.resolveUnknown(databaseSettings(t, databaseSettingsJSON))
	if m.LabelsSwarm.ValueString() != `{"tier":"planned"}` {
		t.Errorf("planned value changed: %v", m.LabelsSwarm)
	}
	var s client.DatabaseSettings
	for v := range swarmJSON(&m, &s) {
		if v.IsUnknown() {
			t.Error("unknown Swarm setting left in state")
		}
	}
	if m.Args.IsUnknown() || m.NetworkIds.IsUnknown() || !m.DetachDokployNetwork.ValueBool() || m.StopGracePeriodSwarm.IsUnknown() {
		t.Errorf("unknown settings not resolved: %+v", m)
	}
}

func TestDatabaseSchemasHaveSettings(t *testing.T) {
	for name, r := range map[string]resource.Resource{"postgres": &PostgresResource{}, "redis": &RedisResource{}} {
		resp := &resource.SchemaResponse{}
		r.Schema(t.Context(), resource.SchemaRequest{}, resp)
		for _, a := range []string{"args", "network_ids", "detach_dokploy_network", "health_check_swarm", "ulimits_swarm", "stop_grace_period_swarm"} {
			if at, ok := resp.Schema.Attributes[a]; !ok || !at.IsOptional() || !at.IsComputed() {
				t.Errorf("%s: %s is missing or not optional and computed", name, a)
			}
		}
	}
}

func TestJSONValidator(t *testing.T) {
	for value, valid := range map[string]bool{`{"a":1}`: true, `null`: true, `{a:1}`: false, ``: false} {
		resp := &validator.StringResponse{}
		jsonValidator{}.ValidateString(t.Context(), validator.StringRequest{ConfigValue: types.StringValue(value)}, resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("%q: valid = %v", value, !resp.Diagnostics.HasError())
		}
	}
}

// Create and Update against a fake that stores the instance the way Dokploy does: create takes only the basic fields,
// update answers true. The resulting state must be fully known and keep the planned text.
func TestDatabaseSettingsCreateAndUpdate(t *testing.T) {
	ctx := t.Context()
	for kind, r := range map[string]func(*client.DokployClient) resource.Resource{
		"postgres": func(c *client.DokployClient) resource.Resource { return &PostgresResource{client: c} },
		"redis":    func(c *client.DokployClient) resource.Resource { return &RedisResource{client: c} },
	} {
		t.Run(kind, func(t *testing.T) {
			row := map[string]any{kind + "Id": "x-1", "replicas": 1, "applicationStatus": "idle", "dockerImage": kind + ":1", "networkIds": []any{},
				"detachDokployNetwork": false, "args": nil, "healthCheckSwarm": nil, "stopGracePeriodSwarm": nil}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				b, _ := io.ReadAll(req.Body)
				var body map[string]any
				_ = json.Unmarshal(b, &body)
				for k, v := range body {
					row[k] = v
				}
				if strings.HasSuffix(req.URL.Path, ".update") {
					_, _ = w.Write([]byte("true"))
					return
				}
				_ = json.NewEncoder(w).Encode(row)
			}))
			defer srv.Close()
			res := r(client.NewDokployClient(srv.URL, "test"))
			sr := &resource.SchemaResponse{}
			res.Schema(ctx, resource.SchemaRequest{}, sr)
			null := tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)
			planOf := func(settings DatabaseSettingsModel, id types.String) tfsdk.Plan {
				p := tfsdk.Plan{Schema: sr.Schema, Raw: null}
				var model any = PostgresResourceModel{ID: id, Name: types.StringValue("db"), AppName: types.StringValue("db"),
					DatabaseName: types.StringValue("app"), DatabaseUser: types.StringValue("app"), DatabasePassword: types.StringValue("x"),
					EnvironmentID: types.StringValue("env-1"), DockerImage: types.StringValue("postgres:1"), Replicas: types.Int64Value(1),
					ApplicationStatus: types.StringValue("idle"), DatabaseSettingsModel: settings}
				if kind == "redis" {
					model = RedisResourceModel{ID: id, Name: types.StringValue("db"), AppNamePrefix: types.StringValue("db"), AppName: types.StringValue("db"),
						DatabasePassword: types.StringValue("x"), EnvironmentID: types.StringValue("env-1"), DockerImage: types.StringValue("redis:1"),
						Replicas: types.Int64Value(1), ApplicationStatus: types.StringValue("idle"), DatabaseSettingsModel: settings}
				}
				if d := p.Set(ctx, model); d.HasError() {
					t.Fatal(d)
				}
				return p
			}

			settings := unknownDatabaseSettings()
			settings.LabelsSwarm = types.StringValue(`{ "tier": "data" }`)
			settings.NetworkIds = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("net-1")})
			created := &resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: null}}
			res.Create(ctx, resource.CreateRequest{Plan: planOf(settings, types.StringUnknown())}, created)
			if created.Diagnostics.HasError() || !created.State.Raw.IsFullyKnown() {
				t.Fatalf("create: %v, state known: %v", created.Diagnostics, created.State.Raw.IsFullyKnown())
			}
			if !reflect.DeepEqual(row["labelsSwarm"], map[string]any{"tier": "data"}) || !reflect.DeepEqual(row["networkIds"], []any{"net-1"}) {
				t.Fatalf("settings not stored: %v", row)
			}

			settings = settings.resolveUnknown(client.DatabaseSettings{NetworkIds: []string{"net-1"}})
			settings.Args = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("-v")})
			settings.DetachDokployNetwork = types.BoolValue(true)
			settings.LabelsSwarm = types.StringValue("null")
			plan := planOf(settings, types.StringValue("x-1"))
			updated := &resource.UpdateResponse{State: created.State}
			res.Update(ctx, resource.UpdateRequest{Plan: plan, State: created.State}, updated)
			if updated.Diagnostics.HasError() || !updated.State.Raw.Equal(plan.Raw) {
				t.Fatalf("update must end in the planned state: %v\n%v\n%v", updated.Diagnostics, updated.State.Raw, plan.Raw)
			}
			if row["labelsSwarm"] != nil || row["detachDokployNetwork"] != true || !reflect.DeepEqual(row["args"], []any{"-v"}) {
				t.Fatalf("update not stored: %v", row)
			}
		})
	}
}
