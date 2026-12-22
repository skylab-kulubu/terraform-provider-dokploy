package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// recorder answers every request with true and keeps the last body of each endpoint.
func recorder(t *testing.T) (*DokployClient, map[string]map[string]any) {
	t.Helper()
	bodies := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		bodies[r.URL.Path] = body
		_, _ = w.Write([]byte("true"))
	}))
	t.Cleanup(srv.Close)
	return NewDokployClient(srv.URL, "test"), bodies
}

// Dokploy rejects application.saveDockerProvider when one of the credential fields is missing.
func TestSaveDockerProviderSendsEmptyCredentials(t *testing.T) {
	c, bodies := recorder(t)
	if err := c.SaveDockerProvider(SaveDockerProviderInput{ApplicationID: "a", DockerImage: "nginx:1"}); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"applicationId": "a", "dockerImage": "nginx:1", "username": "", "password": "", "registryUrl": ""}
	if got := bodies["/application.saveDockerProvider"]; !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %v, want %v", got, want)
	}
}

// Dokploy has no application.remove and no domain.remove. The 404 for a missing endpoint would be taken for an already
// deleted resource, so a wrong name leaves the resource in Dokploy and out of the state.
func TestDeleteEndpoints(t *testing.T) {
	c, bodies := recorder(t)
	if err := c.DeleteApplication("a"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteDomain("d"); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{"/application.delete": {"applicationId": "a"}, "/domain.delete": {"domainId": "d"}}
	if !reflect.DeepEqual(bodies, want) {
		t.Errorf("requests = %v, want %v", bodies, want)
	}
}
