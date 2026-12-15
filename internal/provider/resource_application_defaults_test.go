package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ahmedali6/terraform-provider-dokploy/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func applicationSchema(t *testing.T) schema.Schema {
	t.Helper()
	resp := &resource.SchemaResponse{}
	(&ApplicationResource{}).Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema: %v", resp.Diagnostics)
	}
	return resp.Schema
}

// Dokploy stores no branch and no Docker context path for a docker-source application. A schema default would make
// the generated import configuration (which writes null for them) plan a change on every imported application.
func TestApplicationSchemaHasNoImportBreakingDefaults(t *testing.T) {
	s := applicationSchema(t)
	for _, name := range []string{"branch", "docker_context_path"} {
		a, ok := s.Attributes[name].(schema.StringAttribute)
		if !ok {
			t.Fatalf("%s: not a string attribute", name)
		}
		if a.Default != nil {
			t.Errorf("%s: has a schema default", name)
		}
		if !a.Optional || !a.Computed {
			t.Errorf("%s: want optional and computed", name)
		}
		if len(a.PlanModifiers) == 0 {
			t.Errorf("%s: want UseStateForUnknown so updates keep the prior value", name)
		}
	}
}

func TestUpdatePlanFromApplicationResolvesUnknownBranchAndContext(t *testing.T) {
	plan := ApplicationResourceModel{Branch: types.StringUnknown(), DockerContextPath: types.StringUnknown()}
	updatePlanFromApplication(&plan, &client.Application{SourceType: "docker"})
	if !plan.Branch.IsNull() || !plan.DockerContextPath.IsNull() {
		t.Fatalf("want null for values the API does not return, got branch=%v context=%v", plan.Branch, plan.DockerContextPath)
	}

	plan = ApplicationResourceModel{Branch: types.StringUnknown(), DockerContextPath: types.StringUnknown()}
	updatePlanFromApplication(&plan, &client.Application{Branch: "develop", DockerContextPath: "./app"})
	if plan.Branch.ValueString() != "develop" || plan.DockerContextPath.ValueString() != "./app" {
		t.Fatalf("want API values, got branch=%v context=%v", plan.Branch, plan.DockerContextPath)
	}
}

func TestSaveSourceProviderGithubFallsBackToMain(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/application.saveGithubProvider" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_, _ = w.Write([]byte("true"))
	}))
	defer srv.Close()

	r := &ApplicationResource{client: client.NewDokployClient(srv.URL, "test")}
	plan := ApplicationResourceModel{SourceType: types.StringValue("github"), Branch: types.StringUnknown()}
	if err := r.saveSourceProvider("app-1", &plan); err != nil {
		t.Fatal(err)
	}
	if body["branch"] != "main" {
		t.Fatalf("want branch main when none is configured, got %v", body["branch"])
	}
}
