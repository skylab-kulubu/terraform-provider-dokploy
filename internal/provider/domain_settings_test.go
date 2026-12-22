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
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A domain row of Dokploy v0.30.7 with every setting filled.
const domainRow = `{"domainId":"d-1","host":"a.example.com","https":true,"port":8080,"path":"/v1","applicationId":"app-1",
	"certificateType":"custom","domainType":"application","internalPath":"/api","stripPath":true,
	"middlewares":["auth@file","limit@file"],"forwardAuthEnabled":true,"customEntrypoint":"internal",
	"customCertResolver":"dns","enabled":false}`

func domainFromJSON(t *testing.T, s string) client.Domain {
	t.Helper()
	var d client.Domain
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func strs(v ...string) types.List {
	l := make([]attr.Value, 0, len(v))
	for _, s := range v {
		l = append(l, types.StringValue(s))
	}
	return types.ListValueMust(types.StringType, l)
}

func TestReadDomainSettings(t *testing.T) {
	var st DomainResourceModel
	readDomainSettings(&st, domainFromJSON(t, domainRow))
	if st.DomainType.ValueString() != "application" || st.InternalPath.ValueString() != "/api" || !st.StripPath.ValueBool() ||
		!st.ForwardAuthEnabled.ValueBool() || st.CustomEntrypoint.ValueString() != "internal" ||
		st.CustomCertResolver.ValueString() != "dns" || st.Enabled.IsNull() || st.Enabled.ValueBool() ||
		!st.Middlewares.Equal(strs("auth@file", "limit@file")) {
		t.Fatalf("settings not read: %+v", st)
	}

	// An older Dokploy does not return the fields.
	readDomainSettings(&st, domainFromJSON(t, `{"domainId":"d-1","host":"a.example.com"}`))
	if !st.DomainType.IsNull() || !st.Enabled.IsNull() || !st.InternalPath.IsNull() || !st.Middlewares.IsNull() {
		t.Fatalf("want null without the fields: %+v", st)
	}
}

func TestResolveUnknownDomainSettingsKeepsPlannedValues(t *testing.T) {
	plan := DomainResourceModel{DomainType: types.StringUnknown(), InternalPath: types.StringValue("/planned"), StripPath: types.BoolUnknown(),
		Middlewares: types.ListUnknown(types.StringType), ForwardAuthEnabled: types.BoolUnknown(), CustomEntrypoint: types.StringUnknown(),
		CustomCertResolver: types.StringUnknown(), Enabled: types.BoolValue(true)}
	resolveUnknownDomainSettings(&plan, domainFromJSON(t, domainRow))
	if plan.InternalPath.ValueString() != "/planned" || !plan.Enabled.ValueBool() {
		t.Errorf("planned values changed: %+v", plan)
	}
	if plan.DomainType.ValueString() != "application" || !plan.StripPath.ValueBool() || !plan.ForwardAuthEnabled.ValueBool() ||
		plan.CustomEntrypoint.ValueString() != "internal" || plan.CustomCertResolver.ValueString() != "dns" || plan.Middlewares.IsUnknown() {
		t.Errorf("unknown values not resolved: %+v", plan)
	}
}

func TestDomainSettingsAreSentOnlyWhenKnown(t *testing.T) {
	bodies := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		bodies[r.URL.Path] = m
		_, _ = w.Write([]byte(domainRow))
	}))
	defer srv.Close()
	c := client.NewDokployClient(srv.URL, "test")
	settings := []string{"internalPath", "stripPath", "middlewares", "forwardAuthEnabled", "customEntrypoint", "customCertResolver", "enabled"}

	var none client.Domain
	plan := DomainResourceModel{InternalPath: types.StringUnknown(), Enabled: types.BoolUnknown(), CustomEntrypoint: types.StringUnknown(),
		Middlewares: types.ListUnknown(types.StringType)}
	if d := domainSettingsFromPlan(t.Context(), plan, &none); d.HasError() {
		t.Fatal(d)
	}
	if _, err := c.UpdateDomain(none); err != nil {
		t.Fatal(err)
	}
	for _, k := range settings {
		if _, ok := bodies["/domain.update"][k]; ok {
			t.Errorf("%s sent although it is null or unknown", k)
		}
	}

	var all client.Domain
	plan = DomainResourceModel{InternalPath: types.StringValue("/api"), StripPath: types.BoolValue(true), Middlewares: strs(),
		ForwardAuthEnabled: types.BoolValue(false), CustomEntrypoint: types.StringValue(""), CustomCertResolver: types.StringValue("dns"),
		Enabled: types.BoolValue(false)}
	if d := domainSettingsFromPlan(t.Context(), plan, &all); d.HasError() {
		t.Fatal(d)
	}
	for _, call := range []func(client.Domain) (*client.Domain, error){c.CreateDomain, c.UpdateDomain} {
		if _, err := call(all); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]any{"internalPath": "/api", "stripPath": true, "middlewares": []any{}, "forwardAuthEnabled": false,
		"customEntrypoint": "", "customCertResolver": "dns", "enabled": false}
	for _, k := range settings {
		if got := bodies["/domain.update"][k]; !reflect.DeepEqual(got, want[k]) {
			t.Errorf("domain.update %s = %v, want %v", k, got, want[k])
		}
	}
	// domain.create has no enabled field.
	if _, ok := bodies["/domain.create"]["enabled"]; ok || bodies["/domain.create"]["internalPath"] != "/api" {
		t.Errorf("domain.create payload: %v", bodies["/domain.create"])
	}
}

// Create and Update against a fake that stores the domain the way Dokploy does: create ignores enabled, both calls
// return the stored row. The resulting state must be fully known and keep the planned values.
func TestDomainCreateDisabledAndUpdate(t *testing.T) {
	ctx := t.Context()
	row := map[string]any{"domainId": "d-1", "domainType": "application", "internalPath": "/", "stripPath": false, "middlewares": []any{},
		"forwardAuthEnabled": false, "customEntrypoint": nil, "customCertResolver": nil, "enabled": true}
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		for k, v := range body {
			row[k] = v
		}
		_ = json.NewEncoder(w).Encode(row)
	}))
	defer srv.Close()
	r := &DomainResource{client: client.NewDokployClient(srv.URL, "test")}
	sr := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, sr)
	null := tftypes.NewValue(sr.Schema.Type().TerraformType(ctx), nil)

	plan := DomainResourceModel{ID: types.StringUnknown(), ApplicationID: types.StringValue("app-1"), Host: types.StringValue("a.example.com"),
		ServiceName: types.StringUnknown(), Path: types.StringValue("/v1"), Port: types.Int64Value(8080), HTTPS: types.BoolValue(true),
		CertificateType: types.StringUnknown(), DomainType: types.StringUnknown(), Enabled: types.BoolValue(false),
		InternalPath: types.StringUnknown(), StripPath: types.BoolValue(true), Middlewares: types.ListUnknown(types.StringType),
		ForwardAuthEnabled: types.BoolUnknown(), CustomEntrypoint: types.StringUnknown(), CustomCertResolver: types.StringUnknown()}
	cp := tfsdk.Plan{Schema: sr.Schema, Raw: null}
	if d := cp.Set(ctx, plan); d.HasError() {
		t.Fatal(d)
	}
	created := &resource.CreateResponse{State: tfsdk.State{Schema: sr.Schema, Raw: null}}
	r.Create(ctx, resource.CreateRequest{Plan: cp}, created)
	if created.Diagnostics.HasError() || !created.State.Raw.IsFullyKnown() {
		t.Fatalf("create: %v, state known: %v", created.Diagnostics, created.State.Raw.IsFullyKnown())
	}
	if !reflect.DeepEqual(calls, []string{"/domain.create", "/domain.update"}) || row["enabled"] != false {
		t.Fatalf("want create followed by the update that disables the domain, got %v enabled=%v", calls, row["enabled"])
	}
	var st DomainResourceModel
	if d := created.State.Get(ctx, &st); d.HasError() {
		t.Fatal(d)
	}
	if st.Enabled.ValueBool() || !st.StripPath.ValueBool() || st.InternalPath.ValueString() != "/" || st.DomainType.ValueString() != "application" || !st.CustomEntrypoint.IsNull() {
		t.Fatalf("state after create: %+v", st)
	}

	st.Enabled, st.Middlewares = types.BoolValue(true), strs("auth@file")
	up := tfsdk.Plan{Schema: sr.Schema, Raw: null}
	if d := up.Set(ctx, st); d.HasError() {
		t.Fatal(d)
	}
	updated := &resource.UpdateResponse{State: created.State}
	r.Update(ctx, resource.UpdateRequest{Plan: up, State: created.State}, updated)
	if updated.Diagnostics.HasError() || !updated.State.Raw.Equal(up.Raw) {
		t.Fatalf("update must end in the planned state: %v\n%v\n%v", updated.Diagnostics, updated.State.Raw, up.Raw)
	}
	if row["enabled"] != true || !reflect.DeepEqual(row["middlewares"], []any{"auth@file"}) {
		t.Fatalf("update not stored: %v", row)
	}
}

// domain.update takes all of these together, so a value left unknown in the plan would be sent empty.
func TestDomainKeepsUnconfiguredValues(t *testing.T) {
	s := resourceSchema(t, &DomainResource{})
	for _, name := range []string{"service_name", "path", "certificate_type"} {
		if a, ok := s.Attributes[name].(schema.StringAttribute); !ok || len(a.PlanModifiers) == 0 {
			t.Errorf("%s: want UseStateForUnknown", name)
		}
	}
	if a, ok := s.Attributes["port"].(schema.Int64Attribute); !ok || len(a.PlanModifiers) == 0 {
		t.Error("port: want UseStateForUnknown")
	}
	if a, ok := s.Attributes["https"].(schema.BoolAttribute); !ok || len(a.PlanModifiers) == 0 {
		t.Error("https: want UseStateForUnknown")
	}
}

// A certificate type that is not configured is kept, except when https changes.
func TestDomainCertificateTypeFollowsHTTPS(t *testing.T) {
	ctx := t.Context()
	r := &DomainResource{}
	s := resourceSchema(t, r)
	object := func(https bool, certificate any) tftypes.Value {
		return objectWith(t, s, map[string]tftypes.Value{"id": tftypes.NewValue(tftypes.String, "d-1"),
			"https": tftypes.NewValue(tftypes.Bool, https), "certificate_type": tftypes.NewValue(tftypes.String, certificate)})
	}
	for _, c := range []struct {
		name        string
		https       bool
		configured  any
		wantUnknown bool
	}{
		{"https unchanged", false, nil, false},
		{"https switched on", true, nil, true},
		{"configured type wins", true, "none", false},
	} {
		req := resource.ModifyPlanRequest{
			Config: tfsdk.Config{Schema: s, Raw: object(c.https, c.configured)},
			Plan:   tfsdk.Plan{Schema: s, Raw: object(c.https, "none")},
			State:  tfsdk.State{Schema: s, Raw: object(false, "none")},
		}
		resp := &resource.ModifyPlanResponse{Plan: req.Plan}
		r.ModifyPlan(ctx, req, resp)
		var got types.String
		resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root("certificate_type"), &got)...)
		if resp.Diagnostics.HasError() || got.IsUnknown() != c.wantUnknown {
			t.Errorf("%s: certificate_type = %v, want unknown = %v (%v)", c.name, got, c.wantUnknown, resp.Diagnostics)
		}
	}
}
