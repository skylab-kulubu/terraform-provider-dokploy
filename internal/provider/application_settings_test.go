package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// dokployRecorder is a fake Dokploy with one application. It keeps the bodies of the writes by endpoint.
func dokployRecorder(t *testing.T, application string) (*client.DokployClient, map[string]map[string]any) {
	t.Helper()
	bodies := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(b, &body)
			bodies[r.URL.Path[1:]] = body
			_, _ = w.Write([]byte("true"))
		case r.URL.Path == "/application.one":
			_, _ = w.Write([]byte(application))
		case r.URL.Path == "/application.readTraefikConfig":
			_, _ = w.Write([]byte(`"http: {}"`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return client.NewDokployClient(srv.URL, "test"), bodies
}

// updateBody is what application.update receives for the plan.
func updateBody(t *testing.T, plan, prior ApplicationResourceModel) map[string]any {
	t.Helper()
	c, bodies := dokployRecorder(t, `{"applicationId":"app-1"}`)
	if err := (&ApplicationResource{client: c}).updateGeneralSettings("app-1", &plan, &prior); err != nil {
		t.Fatal(err)
	}
	delete(bodies["application.update"], "applicationId")
	delete(bodies["application.update"], "autoDeploy")
	return bodies["application.update"]
}

func TestApplicationSettingsAreSent(t *testing.T) {
	str, yes, num := types.StringValue, types.BoolValue(true), types.Int64Value(7)
	list := types.ListValueMust(types.StringType, []attr.Value{str("a"), str("b")})
	object := str(`{ "A": 1 }`)
	plan := ApplicationResourceModel{
		Args: list, WatchPaths: list, PreviewLabels: list,
		BuildRegistryId: str("br"), BuildServerId: str("bs"), RegistryId: str("r"), RollbackRegistryId: str("rr"),
		CleanCache: yes, Enabled: yes, RollbackActive: yes,
		DropBuildPath: str("/d"), Title: str("t"), Subtitle: str("s"),
		IsPreviewDeploymentsActive: yes, PreviewHttps: yes, PreviewRequireCollaboratorPermissions: yes,
		PreviewEnv: str("E=1"), PreviewBuildArgs: str("A=1"), PreviewBuildSecrets: str("S=1"), PreviewWildcard: str("*.example.com"),
		PreviewPath: str("/p"), PreviewCertificateType: str("custom"), PreviewCustomCertResolver: str("own"),
		PreviewPort: num, PreviewLimit: num, StopGracePeriodSwarm: num,
		HealthCheckSwarm: object, RestartPolicySwarm: object, PlacementSwarm: object, UpdateConfigSwarm: object,
		RollbackConfigSwarm: object, ModeSwarm: object, LabelsSwarm: object, EndpointSpecSwarm: object,
		NetworkSwarm: str(`[{"Target":"net"}]`),
	}
	items, o := []any{"a", "b"}, map[string]any{"A": 1.0}
	want := map[string]any{
		"args": items, "watchPaths": items, "previewLabels": items,
		"buildRegistryId": "br", "buildServerId": "bs", "registryId": "r", "rollbackRegistryId": "rr",
		"cleanCache": true, "enabled": true, "rollbackActive": true,
		"dropBuildPath": "/d", "title": "t", "subtitle": "s",
		"isPreviewDeploymentsActive": true, "previewHttps": true, "previewRequireCollaboratorPermissions": true,
		"previewEnv": "E=1", "previewBuildArgs": "A=1", "previewBuildSecrets": "S=1", "previewWildcard": "*.example.com",
		"previewPath": "/p", "previewCertificateType": "custom", "previewCustomCertResolver": "own",
		"previewPort": 7.0, "previewLimit": 7.0, "stopGracePeriodSwarm": 7.0,
		"healthCheckSwarm": o, "restartPolicySwarm": o, "placementSwarm": o, "updateConfigSwarm": o,
		"rollbackConfigSwarm": o, "modeSwarm": o, "labelsSwarm": o, "endpointSpecSwarm": o,
		"networkSwarm": []any{map[string]any{"Target": "net"}},
	}
	if got := updateBody(t, plan, ApplicationResourceModel{}); !reflect.DeepEqual(got, want) {
		t.Errorf("application.update = %v\nwant %v", got, want)
	}

	// Nothing changed: nothing is sent. Only the changed value is sent otherwise, and jsonencode(null) clears.
	if got := updateBody(t, plan, plan); len(got) != 0 {
		t.Errorf("unchanged settings were sent: %v", got)
	}
	changed := plan
	changed.PreviewHttps, changed.LabelsSwarm = types.BoolValue(false), str("null")
	if got := updateBody(t, changed, plan); !reflect.DeepEqual(got, map[string]any{"previewHttps": false, "labelsSwarm": nil}) {
		t.Errorf("want only the two changed settings, got %v", got)
	}
}

func TestReadApplicationSettings(t *testing.T) {
	var app client.Application
	if err := json.Unmarshal([]byte(`{"args":["-c","sleep 1"],"previewLabels":["preview"],"labelsSwarm":{"b":"2","a":"1"},
		"modeSwarm":null,"stopGracePeriodSwarm":5}`), &app); err != nil {
		t.Fatal(err)
	}
	written := types.StringValue(`{ "a": "1", "b": "2" }`)
	state := ApplicationResourceModel{LabelsSwarm: written, ModeSwarm: types.StringValue(`{"Global":{}}`)}
	readApplicationIntoState(&state, &app)
	if len(state.Args.Elements()) != 2 || len(state.PreviewLabels.Elements()) != 1 || state.StopGracePeriodSwarm.ValueInt64() != 5 {
		t.Errorf("args=%v preview_labels=%v stop_grace_period_swarm=%v", state.Args, state.PreviewLabels, state.StopGracePeriodSwarm)
	}
	if !state.LabelsSwarm.Equal(written) {
		t.Errorf("JSON that means the same must keep its text, got %v", state.LabelsSwarm)
	}
	if !state.ModeSwarm.IsNull() {
		t.Errorf("a setting removed in Dokploy must become null, got %v", state.ModeSwarm)
	}

	// Older releases return a single string.
	if err := json.Unmarshal([]byte(`{"args":"npm start"}`), &app); err != nil || len(app.Args) != 1 || app.Args[0] != "npm start" {
		t.Errorf("args = %q (%v)", app.Args, err)
	}
}

// An attribute that is unknown in an update would be sent as an empty value or shown as a change.
func TestApplicationKeepsUnconfiguredValues(t *testing.T) {
	for name, a := range resourceSchema(t, &ApplicationResource{}).Attributes {
		if !a.IsOptional() || !a.IsComputed() {
			continue
		}
		kept := false
		switch a := a.(type) {
		case schema.StringAttribute:
			kept = len(a.PlanModifiers) > 0 || a.Default != nil
		case schema.BoolAttribute:
			kept = len(a.PlanModifiers) > 0 || a.Default != nil
		case schema.Int64Attribute:
			kept = len(a.PlanModifiers) > 0 || a.Default != nil
		case schema.ListAttribute:
			kept = len(a.PlanModifiers) > 0 || a.Default != nil
		}
		if !kept {
			t.Errorf("%s: want UseStateForUnknown or a default", name)
		}
	}
}

func TestApplicationUpdateLeavesTheRestAlone(t *testing.T) {
	c, bodies := dokployRecorder(t, `{"applicationId":"app-1","title":"new"}`)
	r := &ApplicationResource{client: c}
	s := resourceSchema(t, r)
	str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	object := func(title, traefik string) tftypes.Value {
		return objectWith(t, s, map[string]tftypes.Value{"id": str("app-1"), "name": str("web"), "source_type": str("github"),
			"build_type": str("railpack"), "railpack_version": str("0.15.4"), "heroku_version": str("24"),
			"is_static_spa": tftypes.NewValue(tftypes.Bool, true), "title": str(title), "traefik_config": str(traefik)})
	}
	update := func(traefik string) {
		req := resource.UpdateRequest{Plan: tfsdk.Plan{Schema: s, Raw: object("new", traefik)}, State: tfsdk.State{Schema: s, Raw: object("old", "http: {}")}}
		resp := &resource.UpdateResponse{State: req.State}
		r.Update(t.Context(), req, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
	}
	update("http: {}")
	if bodies["application.update"]["title"] != "new" {
		t.Errorf("title not sent: %v", bodies["application.update"])
	}
	build := bodies["application.saveBuildType"]
	if build["railpackVersion"] != "0.15.4" || build["herokuVersion"] != "24" || build["isStaticSpa"] != true {
		t.Errorf("build versions not kept: %v", build)
	}
	if b, ok := bodies["application.updateTraefikConfig"]; ok {
		t.Errorf("an unchanged Traefik config was written: %v", b)
	}
	update("tcp: {}")
	if bodies["application.updateTraefikConfig"]["traefikConfig"] != "tcp: {}" {
		t.Errorf("a changed Traefik config was not written: %v", bodies["application.updateTraefikConfig"])
	}
}

// Between the plan and the apply a release may write a newer image or environment. Only a value that the plan changes is
// written, and the newer value does not end up in the state in place of the planned one.
func TestApplicationUpdateWritesOnlyChangedImageAndEnv(t *testing.T) {
	c, bodies := dokployRecorder(t, `{"applicationId":"app-1","sourceType":"docker","dockerImage":"web:3","env":"A=3","registryUrl":"ghcr.io","createEnvFile":false}`)
	r := &ApplicationResource{client: c}
	s := resourceSchema(t, r)
	base := map[string]string{"id": "app-1", "name": "web", "source_type": "docker", "docker_image": "web:1", "env": "A=1",
		"build_args": "B=1", "title": "old"}
	object := func(changes map[string]string) tftypes.Value {
		values := map[string]tftypes.Value{"create_env_file": tftypes.NewValue(tftypes.Bool, true)}
		for _, m := range []map[string]string{base, changes} {
			for k, v := range m {
				values[k] = tftypes.NewValue(tftypes.String, v)
			}
		}
		return objectWith(t, s, values)
	}
	for _, tc := range []struct {
		name    string
		changes map[string]string
		image   any // dockerImage and env that are written; nil: none
		env     any
	}{
		{"title", map[string]string{"title": "new"}, nil, nil},
		{"image", map[string]string{"docker_image": "web:2"}, "web:2", nil},
		{"registry user", map[string]string{"username": "u"}, "web:1", nil},
		{"env", map[string]string{"env": "A=2"}, nil, "A=2"},
		{"build args", map[string]string{"build_args": "B=2"}, nil, "A=1"},
	} {
		clear(bodies)
		req := resource.UpdateRequest{Plan: tfsdk.Plan{Schema: s, Raw: object(tc.changes)}, State: tfsdk.State{Schema: s, Raw: object(nil)}}
		resp := &resource.UpdateResponse{State: req.State}
		r.Update(t.Context(), req, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if got := bodies["application.saveDockerProvider"]["dockerImage"]; got != tc.image {
			t.Errorf("%s: written image = %v, want %v", tc.name, got, tc.image)
		}
		if got := bodies["application.saveEnvironment"]["env"]; got != tc.env {
			t.Errorf("%s: written env = %v, want %v", tc.name, got, tc.env)
		}
		for _, name := range []string{"docker_image", "env"} {
			want := base[name]
			if v, ok := tc.changes[name]; ok {
				want = v
			}
			if got := stateString(t, resp.State, name); got.ValueString() != want {
				t.Errorf("%s: %s in the state = %v, want the planned %q", tc.name, name, got, want)
			}
		}
	}
}

func TestApplicationServerCannotChange(t *testing.T) {
	r := &ApplicationResource{}
	s := resourceSchema(t, r)
	object := func(server any) tftypes.Value {
		return objectWith(t, s, map[string]tftypes.Value{"server_id": tftypes.NewValue(tftypes.String, server)})
	}
	for _, c := range []struct {
		from, to any
		wantErr  bool
	}{{nil, nil, false}, {"a", "a", false}, {nil, "a", true}, {"a", "b", true}, {"a", nil, true}} {
		req := resource.ModifyPlanRequest{Plan: tfsdk.Plan{Schema: s, Raw: object(c.to)}, State: tfsdk.State{Schema: s, Raw: object(c.from)}}
		resp := &resource.ModifyPlanResponse{Plan: req.Plan}
		r.ModifyPlan(t.Context(), req, resp)
		if resp.Diagnostics.HasError() != c.wantErr || len(resp.RequiresReplace) != 0 {
			t.Errorf("%v to %v: %v, want error = %v", c.from, c.to, resp.Diagnostics, c.wantErr)
		}
	}
}
