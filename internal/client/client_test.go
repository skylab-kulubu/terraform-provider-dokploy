package client

import (
	"encoding/json"
	"errors"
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

// Dokploy rejects application.saveGitProvider when one of these fields is missing. The SSH key is optional, and an empty
// one is not a valid key.
func TestSaveGitProviderSendsEmptyFields(t *testing.T) {
	c, bodies := recorder(t)
	if err := c.SaveGitProvider(SaveGitProviderInput{ApplicationID: "a", CustomGitUrl: "https://example.com/a.git", CustomGitBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"applicationId": "a", "customGitUrl": "https://example.com/a.git", "customGitBranch": "main",
		"customGitBuildPath": "", "enableSubmodules": false, "watchPaths": []any{}}
	if got := bodies["/application.saveGitProvider"]; !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %v, want %v", got, want)
	}
	if err := c.SaveGitProvider(SaveGitProviderInput{ApplicationID: "a", CustomGitSSHKeyId: "key", EnableSubmodules: true, WatchPaths: []string{"src/**"}}); err != nil {
		t.Fatal(err)
	}
	want = map[string]any{"applicationId": "a", "customGitUrl": "", "customGitBranch": "", "customGitBuildPath": "",
		"customGitSSHKeyId": "key", "enableSubmodules": true, "watchPaths": []any{"src/**"}}
	if got := bodies["/application.saveGitProvider"]; !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %v, want %v", got, want)
	}
}

// Only Dokploy's own answer for the resource means that it is gone; anything else must stay an error.
func TestNotFound(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, body string
		status               int
		want                 bool
	}{
		{"application", "application.one?applicationId=a", `{"message":"Application not found","code":"NOT_FOUND"}`, 404, true},
		{"access check of a service", "application.delete", `{"message":"Service not found","code":"NOT_FOUND"}`, 404, true},
		{"domain", "domain.delete", `{"message":"Domain not found","code":"NOT_FOUND"}`, 404, true},
		{"other letter case", "mysql.one?mysqlId=a", `{"message":"MySql not found","code":"NOT_FOUND"}`, 404, true},
		{"mount", "mounts.one?mountId=a", `{"message":"Mount not found","code":"NOT_FOUND"}`, 404, true},
		{"environment", "environment.remove", `{"message":"Environment not found","code":"NOT_FOUND"}`, 404, true},
		{"backup.remove", "backup.remove", `{"message":"Backup not found","code":"BAD_REQUEST"}`, 400, true},
		{"another error of backup.remove", "backup.remove", `{"message":"Service not found","code":"BAD_REQUEST"}`, 400, false},
		{"400 of another endpoint", "backup.update", `{"message":"Backup not found","code":"BAD_REQUEST"}`, 400, false},
		{"missing endpoint", "application.one?applicationId=a", `{"message":"Not found","code":"NOT_FOUND"}`, 404, false},
		{"another resource", "application.one?applicationId=a", `{"message":"Organization not found","code":"NOT_FOUND"}`, 404, false},
		{"no code", "application.one?applicationId=a", `{"message":"Application not found"}`, 404, false},
		{"proxy", "application.one?applicationId=a", "404 page not found\n", 404, false},
		{"empty", "application.one?applicationId=a", "", 404, false},
		{"other status", "application.one?applicationId=a", `{"message":"Application not found","code":"NOT_FOUND"}`, 502, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		_, err := NewDokployClient(srv.URL, "test").doRequest("GET", tc.endpoint, nil)
		srv.Close()
		if err == nil || errors.Is(err, ErrNotFound) != tc.want {
			t.Errorf("%s: %v, want ErrNotFound = %v", tc.name, err, tc.want)
		}
	}
}

// Dokploy has no application.remove and no domain.remove: a wrong name would leave the resource in Dokploy.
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
