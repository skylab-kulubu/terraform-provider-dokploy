package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A resource that was deleted in the Dokploy panel leaves the state on the next read, and deleting it is not an error.
// Any other failure must keep it: the next plan would create it a second time.
func TestResourceDeletedOutside(t *testing.T) {
	const missingEndpoint = `{"message":"Not found","code":"NOT_FOUND"}`
	for name, tc := range map[string]struct {
		resource func(*client.DokployClient) resource.Resource
		read     string // Answer to the read; 404.
		status   int    // Answer to the delete.
		remove   string
	}{
		"mount": {func(c *client.DokployClient) resource.Resource { return &MountResource{client: c} },
			`{"message":"Mount not found","code":"NOT_FOUND"}`, 404, `{"message":"Mount not found","code":"NOT_FOUND"}`},
		"project": {func(c *client.DokployClient) resource.Resource { return &ProjectResource{client: c} },
			`{"message":"Project not found","code":"NOT_FOUND"}`, 404, `{"message":"Project not found","code":"NOT_FOUND"}`},
		"environment": {func(c *client.DokployClient) resource.Resource { return &EnvironmentResource{client: c} },
			`{"message":"Project not found","code":"NOT_FOUND"}`, 404, `{"message":"Environment not found","code":"NOT_FOUND"}`},
		"redirect": {func(c *client.DokployClient) resource.Resource { return &RedirectResource{client: c} },
			`{"message":"Redirect not found","code":"NOT_FOUND"}`, 404, `{"message":"Redirect not found","code":"NOT_FOUND"}`},
		"registry": {func(c *client.DokployClient) resource.Resource { return &RegistryResource{client: c} },
			`{"message":"Registry not found","code":"NOT_FOUND"}`, 404, `{"message":"Registry not found","code":"NOT_FOUND"}`},
		"backup": {func(c *client.DokployClient) resource.Resource { return &BackupResource{client: c} },
			`{"message":"Backup not found","code":"NOT_FOUND"}`, 400, `{"message":"Backup not found","code":"BAD_REQUEST"}`},
	} {
		run := func(read string, status int, remove string) (tfsdk.State, bool, bool) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(read))
					return
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(remove))
			}))
			defer srv.Close()
			r := tc.resource(client.NewDokployClient(srv.URL, "test"))
			s := resourceSchema(t, r)
			state := tfsdk.State{Schema: s, Raw: objectWith(t, s, map[string]tftypes.Value{"id": tftypes.NewValue(tftypes.String, "x")})}
			readResp := &resource.ReadResponse{State: state}
			r.Read(t.Context(), resource.ReadRequest{State: state}, readResp)
			deleteResp := &resource.DeleteResponse{State: state}
			r.Delete(t.Context(), resource.DeleteRequest{State: state}, deleteResp)
			return readResp.State, readResp.Diagnostics.HasError(), deleteResp.Diagnostics.HasError()
		}
		if st, readErr, deleteErr := run(tc.read, tc.status, tc.remove); !st.Raw.IsNull() || readErr || deleteErr {
			t.Errorf("%s deleted in the panel: removed from state = %v, read error = %v, delete error = %v", name, st.Raw.IsNull(), readErr, deleteErr)
		}
		if st, readErr, deleteErr := run(missingEndpoint, 404, missingEndpoint); st.Raw.IsNull() || !readErr || !deleteErr {
			t.Errorf("%s, missing endpoint: removed from state = %v, read error = %v, delete error = %v", name, st.Raw.IsNull(), readErr, deleteErr)
		}
	}
}

// port.one answers every failure with "Port not found", so only the ports of the application decide.
func TestPortDeletedOutside(t *testing.T) {
	const noApplication = `{"message":"Service not found","code":"NOT_FOUND"}`
	for _, tc := range []struct {
		name, applicationID string
		status              int // Answer to application.one.
		body                string
		gone                bool
	}{
		{"not in the application", "app-1", 200, `{"applicationId":"app-1","ports":[{"portId":"other"}]}`, true},
		{"no ports left", "app-1", 200, `{"applicationId":"app-1","ports":[]}`, true},
		{"application deleted", "app-1", 404, noApplication, true},
		{"still in the application", "app-1", 200, `{"applicationId":"app-1","ports":[{"portId":"x"}]}`, false},
		{"answer without ports", "app-1", 200, `{"applicationId":"app-1"}`, false},
		{"access denied", "app-1", 401, `{"message":"You don't have access to this service","code":"UNAUTHORIZED"}`, false},
		{"application unknown, as on import", "", 404, noApplication, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/application.one":
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			case "/port.one":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"Port not found","code":"BAD_REQUEST"}`))
			case "/port.delete":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"Port not found","code":"NOT_FOUND"}`))
			}
		}))
		r := &PortResource{client: client.NewDokployClient(srv.URL, "test")}
		s := resourceSchema(t, r)
		str := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
		state := tfsdk.State{Schema: s, Raw: objectWith(t, s, map[string]tftypes.Value{"id": str("x"), "application_id": str(tc.applicationID)})}
		readResp := &resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, readResp)
		if readResp.State.Raw.IsNull() != tc.gone || readResp.Diagnostics.HasError() == tc.gone {
			t.Errorf("%s: removed from state = %v, errors = %v, want removed = %v", tc.name, readResp.State.Raw.IsNull(), readResp.Diagnostics, tc.gone)
		}
		deleteResp := &resource.DeleteResponse{State: state}
		r.Delete(t.Context(), resource.DeleteRequest{State: state}, deleteResp)
		srv.Close()
		if deleteResp.Diagnostics.HasError() {
			t.Errorf("%s: deleting a port that is gone: %v", tc.name, deleteResp.Diagnostics)
		}
	}
}
