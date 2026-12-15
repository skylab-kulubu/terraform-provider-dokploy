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

// These columns are nullable in Dokploy; a docker-source application has no branch and no Docker context path. A schema
// default would make the generated import configuration (which writes null for them) plan a change.
func TestApplicationSchemaHasNoImportBreakingDefaults(t *testing.T) {
	s := applicationSchema(t)
	for _, name := range []string{"branch", "docker_context_path", "dockerfile_path", "trigger_type"} {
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

func TestUpdatePlanFromApplicationResolvesUnknownDefaults(t *testing.T) {
	unknown := func() ApplicationResourceModel {
		return ApplicationResourceModel{Branch: types.StringUnknown(), DockerContextPath: types.StringUnknown(),
			DockerfilePath: types.StringUnknown(), TriggerType: types.StringUnknown()}
	}
	plan := unknown()
	updatePlanFromApplication(&plan, &client.Application{SourceType: "docker"})
	if !plan.Branch.IsNull() || !plan.DockerContextPath.IsNull() || !plan.DockerfilePath.IsNull() || !plan.TriggerType.IsNull() {
		t.Fatalf("want null for values the API does not return, got branch=%v context=%v dockerfile=%v trigger=%v",
			plan.Branch, plan.DockerContextPath, plan.DockerfilePath, plan.TriggerType)
	}

	plan = unknown()
	updatePlanFromApplication(&plan, &client.Application{Branch: "develop", DockerContextPath: "./app", DockerfilePath: "Dockerfile.prod", TriggerType: "tag"})
	if plan.Branch.ValueString() != "develop" || plan.DockerContextPath.ValueString() != "./app" ||
		plan.DockerfilePath.ValueString() != "Dockerfile.prod" || plan.TriggerType.ValueString() != "tag" {
		t.Fatalf("want API values, got branch=%v context=%v dockerfile=%v trigger=%v",
			plan.Branch, plan.DockerContextPath, plan.DockerfilePath, plan.TriggerType)
	}
}

func TestSaveSourceProviderGithubKeepsOldDefaults(t *testing.T) {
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
	plan := ApplicationResourceModel{SourceType: types.StringValue("github"), Branch: types.StringUnknown(), TriggerType: types.StringUnknown()}
	if err := r.saveSourceProvider("app-1", &plan); err != nil {
		t.Fatal(err)
	}
	if body["branch"] != "main" || body["triggerType"] != "push" {
		t.Fatalf("want branch main and trigger push when not configured, got %v and %v", body["branch"], body["triggerType"])
	}
}
