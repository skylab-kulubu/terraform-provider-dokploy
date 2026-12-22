package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// objectWith is a value of the schema's object type: the given attributes, every other attribute null.
func objectWith(t *testing.T, s schema.Schema, set map[string]tftypes.Value) tftypes.Value {
	t.Helper()
	ctx := context.Background()
	typ, ok := s.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := set[name]; ok {
			vals[name] = v
			continue
		}
		vals[name] = tftypes.NewValue(at, nil)
	}
	return tftypes.NewValue(typ, vals)
}

func resourceSchema(t *testing.T, r resource.Resource) schema.Schema {
	t.Helper()
	resp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp.Schema
}

// readAfterImport runs Read the way an import does: the prior state holds only the ID.
func readAfterImport(t *testing.T, r resource.Resource, id string) tfsdk.State {
	t.Helper()
	s := resourceSchema(t, r)
	req := resource.ReadRequest{State: tfsdk.State{Schema: s, Raw: objectWith(t, s, map[string]tftypes.Value{
		"id": tftypes.NewValue(tftypes.String, id),
	})}}
	resp := &resource.ReadResponse{State: req.State}
	r.Read(context.Background(), req, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	return resp.State
}

func stateString(t *testing.T, st tfsdk.State, name string) types.String {
	t.Helper()
	var v types.String
	if d := st.GetAttribute(context.Background(), path.Root(name), &v); d.HasError() {
		t.Fatalf("%s: %v", name, d)
	}
	return v
}

func fakeDokploy(t *testing.T, routes map[string]string) *client.DokployClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return client.NewDokployClient(srv.URL, "test")
}

func TestDatabasePasswordIsOptionalComputedSensitive(t *testing.T) {
	for name, r := range map[string]resource.Resource{"postgres": &PostgresResource{}, "redis": &RedisResource{}} {
		a, ok := resourceSchema(t, r).Attributes["database_password"].(schema.StringAttribute)
		if !ok || a.Required || !a.Optional || !a.Computed || !a.Sensitive {
			t.Errorf("%s database_password: required=%v optional=%v computed=%v sensitive=%v", name, a.Required, a.Optional, a.Computed, a.Sensitive)
		}
	}
}

func TestAppNamePrefix(t *testing.T) {
	for in, want := range map[string]string{
		"sky-lab-production-cache-a1B2c3": "sky-lab-production-cache",
		"cache-abcdef":                    "cache",
		"cache":                           "cache",
		"cache-abc":                       "cache-abc",
	} {
		if got := appNamePrefix(in); got != want {
			t.Errorf("appNamePrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDatabasePasswordFromAPI(t *testing.T) {
	if got := databasePasswordFromAPI(types.StringNull(), "s3cret"); got.ValueString() != "s3cret" {
		t.Errorf("import: %v", got)
	}
	if got := databasePasswordFromAPI(types.StringValue("configured"), ""); got.ValueString() != "configured" {
		t.Errorf("API without the field must keep the configured value: %v", got)
	}
	if got := databasePasswordFromAPI(types.StringUnknown(), ""); !got.IsNull() {
		t.Errorf("unknown must resolve to null: %v", got)
	}
}

func TestRedisReadAfterImportFillsRequiredFields(t *testing.T) {
	c := fakeDokploy(t, map[string]string{"/redis.one": `{
		"redisId": "r-1", "name": "cache", "appName": "sky-lab-production-cache-a1B2c3", "databasePassword": "s3cret",
		"dockerImage": "redis:8", "environmentId": "env-1", "applicationStatus": "done", "replicas": 1,
		"networkIds": [], "mounts": []}`})
	st := readAfterImport(t, &RedisResource{client: c}, "r-1")
	if v := stateString(t, st, "app_name_prefix"); v.ValueString() != "sky-lab-production-cache" {
		t.Errorf("app_name_prefix = %v", v)
	}
	if v := stateString(t, st, "database_password"); v.ValueString() != "s3cret" {
		t.Error("database_password not read")
	}
}

func TestPostgresReadAfterImportFillsPassword(t *testing.T) {
	c := fakeDokploy(t, map[string]string{"/postgres.one": `{
		"postgresId": "p-1", "name": "db", "appName": "sky-lab-production-db-a1B2c3", "databaseName": "app",
		"databaseUser": "app", "databasePassword": "s3cret", "dockerImage": "postgres:16", "environmentId": "env-1",
		"applicationStatus": "done", "replicas": 1}`})
	st := readAfterImport(t, &PostgresResource{client: c}, "p-1")
	if v := stateString(t, st, "database_password"); v.ValueString() != "s3cret" {
		t.Error("database_password not read")
	}
	if v := stateString(t, st, "app_name"); v.ValueString() != "sky-lab-production-db-a1B2c3" {
		t.Errorf("app_name = %v", v)
	}
}

func TestDatabasePasswordRequiredOnCreateOnly(t *testing.T) {
	for name, r := range map[string]resource.ResourceWithModifyPlan{"postgres": &PostgresResource{}, "redis": &RedisResource{}} {
		s := resourceSchema(t, r)
		cfg := objectWith(t, s, nil)
		run := func(state tftypes.Value) bool {
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: cfg},
				Plan:   tfsdk.Plan{Schema: s, Raw: cfg},
				State:  tfsdk.State{Schema: s, Raw: state},
			}
			resp := &resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(context.Background(), req, resp)
			return resp.Diagnostics.HasError()
		}
		if !run(tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)) {
			t.Errorf("%s: create without database_password must fail", name)
		}
		if run(objectWith(t, s, map[string]tftypes.Value{"id": tftypes.NewValue(tftypes.String, "x")})) {
			t.Errorf("%s: an existing (imported) instance must not need database_password in configuration", name)
		}
	}
}

// A changed prefix must never plan a replacement (that deletes the data); it is an error unless it also describes the
// existing app name.
func TestDatabasePrefixChangeNeverReplaces(t *testing.T) {
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	for attribute, r := range map[string]resource.ResourceWithModifyPlan{"app_name": &PostgresResource{}, "app_name_prefix": &RedisResource{}} {
		s := resourceSchema(t, r)
		if a, ok := s.Attributes[attribute].(schema.StringAttribute); !ok || len(a.PlanModifiers) != 0 {
			t.Fatalf("%s must have no plan modifier (RequiresReplace deletes the instance)", attribute)
		}
		object := func(prefix string) tftypes.Value {
			v := map[string]tftypes.Value{"id": str("x-1"), "app_name": str("cache-a1B2c3"), "database_password": str("x")}
			v[attribute] = str(prefix)
			return objectWith(t, s, v)
		}
		for prefix, wantErr := range map[string]bool{"cache": false, "cache-a1B2c3": false, "other": true, "cache-a1B2c": true} {
			plan := object(prefix)
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: plan},
				Plan:   tfsdk.Plan{Schema: s, Raw: plan},
				State:  tfsdk.State{Schema: s, Raw: object("cache-a1B2c3")},
			}
			resp := &resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(t.Context(), req, resp)
			if resp.Diagnostics.HasError() != wantErr || len(resp.RequiresReplace) != 0 {
				t.Errorf("%s %q: error=%v replace=%v, want error=%v and no replacement", attribute, prefix, resp.Diagnostics, resp.RequiresReplace, wantErr)
			}
		}
	}
}

// The environment can hold passwords, so it must not be printed in a plan; not configured, it is read from Dokploy.
func TestDatabaseEnvIsOptionalComputedSensitive(t *testing.T) {
	for name, r := range map[string]resource.Resource{"postgres": &PostgresResource{}, "redis": &RedisResource{}} {
		a, ok := resourceSchema(t, r).Attributes["env"].(schema.StringAttribute)
		if !ok || !a.Optional || !a.Computed || !a.Sensitive || len(a.PlanModifiers) == 0 {
			t.Errorf("%s env: optional=%v computed=%v sensitive=%v modifiers=%d", name, a.Optional, a.Computed, a.Sensitive, len(a.PlanModifiers))
		}
	}
}
