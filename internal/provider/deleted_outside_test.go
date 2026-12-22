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
