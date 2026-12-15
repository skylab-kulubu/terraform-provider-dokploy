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
	"github.com/hashicorp/terraform-plugin-framework/types"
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
