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

// application.saveEnvironment takes every field, so changing the variables must send the other ones back unchanged.
func TestUpdateApplicationEnvKeepsBuildValues(t *testing.T) {
	env := "A=1"
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			env, _ = body["env"].(string)
			_, _ = w.Write([]byte("true"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"applicationId": "a", "env": env, "buildArgs": "B=1", "buildSecrets": "S=1", "createEnvFile": true})
	}))
	defer srv.Close()
	c := NewDokployClient(srv.URL, "test")
	set := func(v string) func(map[string]string) { return func(m map[string]string) { m["A"] = v } }
	if err := c.UpdateApplicationEnv("a", set("2"), nil); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"applicationId": "a", "env": "A=2", "buildArgs": "B=1", "buildSecrets": "S=1", "createEnvFile": true}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("payload = %v, want %v", body, want)
	}
	off := false
	if err := c.UpdateApplicationEnv("a", set("3"), &off); err != nil || body["createEnvFile"] != false {
		t.Errorf("createEnvFile = %v (%v), want the given value", body["createEnvFile"], err)
	}
}
