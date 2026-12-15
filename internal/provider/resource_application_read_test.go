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

// Attributes that Read takes from Dokploy even when they are not configured. They are optional and computed so a
// configuration that leaves them out does not plan a change, and an import (where nothing is configured yet) still
// carries their values into state.
var applicationReadFromAPI = map[string]bool{ // name → sensitive
	"env": true, "build_args": true, "build_secrets": true, "password": true,
	"preview_env": true, "preview_build_args": true, "preview_build_secrets": true,
	"build_path": false, "github_build_path": false, "gitlab_build_path": false,
	"bitbucket_build_path": false, "gitea_build_path": false, "custom_git_build_path": false,
}

func TestApplicationSchemaReadFromAPIAttributes(t *testing.T) {
	resp := &resource.SchemaResponse{}
	(&ApplicationResource{}).Schema(context.Background(), resource.SchemaRequest{}, resp)
	for name, sensitive := range applicationReadFromAPI {
		a, ok := resp.Schema.Attributes[name].(schema.StringAttribute)
		if !ok {
			t.Fatalf("%s: not a string attribute", name)
		}
		if !a.Optional || !a.Computed {
			t.Errorf("%s: want optional and computed", name)
		}
		if a.Sensitive != sensitive {
			t.Errorf("%s: sensitive = %v, want %v", name, a.Sensitive, sensitive)
		}
		if len(a.PlanModifiers) == 0 {
			t.Errorf("%s: want UseStateForUnknown", name)
		}
	}
	if d, _ := resp.Schema.Attributes["dockerfile"].(schema.StringAttribute); d.DeprecationMessage == "" {
		t.Error("dockerfile: want a deprecation message (Dokploy has no inline Dockerfile field)")
	}
}

func TestReadApplicationIntoStateFillsUnconfiguredFields(t *testing.T) {
	// State right after ImportState: only the ID is known.
	state := ApplicationResourceModel{ID: types.StringValue("app-1")}
	app := &client.Application{
		Name: "web", SourceType: "docker", DockerImage: "ghcr.io/example/web:1.0.0",
		Env: "A=1\nB=${{vault.prod.web.b}}", BuildArgs: "X=1", BuildSecrets: "S=1", Password: "registry-password",
		PreviewEnv: "P=1", PreviewBuildArgs: "PB=1", PreviewBuildSecrets: "PS=1",
		BuildPath: "/", GitlabBuildPath: "/", BitbucketBuildPath: "/", GiteaBuildPath: "/", CustomGitBuildPath: "/src",
		DockerfilePath: "Dockerfile",
	}
	readApplicationIntoState(&state, app)

	want := map[string]types.String{
		"env": state.Env, "build_args": state.BuildArgs, "build_secrets": state.BuildSecrets, "password": state.Password,
		"preview_env": state.PreviewEnv, "preview_build_args": state.PreviewBuildArgs,
		"preview_build_secrets": state.PreviewBuildSecrets, "build_path": state.BuildPath,
		"github_build_path": state.GithubBuildPath, "gitlab_build_path": state.GitlabBuildPath,
		"bitbucket_build_path": state.BitbucketBuildPath, "gitea_build_path": state.GiteaBuildPath,
		"custom_git_build_path": state.CustomGitBuildPath,
	}
	for name, v := range want {
		if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
			t.Errorf("%s: not read from the API", name)
		}
	}
	if state.Env.ValueString() != app.Env || state.BuildPath.ValueString() != "/" || state.CustomGitBuildPath.ValueString() != "/src" {
		t.Errorf("values differ from the API: env=%q build_path=%q custom=%q", state.Env.ValueString(), state.BuildPath.ValueString(), state.CustomGitBuildPath.ValueString())
	}
	if state.DockerfilePath.ValueString() != "Dockerfile" || !state.Dockerfile.IsNull() {
		t.Errorf("Dokploy's dockerfile (a path) belongs in dockerfile_path: path=%v dockerfile=%v", state.DockerfilePath, state.Dockerfile)
	}

	// Values removed in Dokploy become null on the next refresh.
	readApplicationIntoState(&state, &client.Application{Name: "web"})
	if !state.Env.IsNull() || !state.BuildSecrets.IsNull() || !state.BuildPath.IsNull() {
		t.Errorf("want null after the API cleared the values: env=%v secrets=%v build_path=%v", state.Env, state.BuildSecrets, state.BuildPath)
	}
}

func TestStringFromAPI(t *testing.T) {
	cases := []struct {
		name  string
		prior types.String
		api   string
		want  types.String
	}{
		{"api value", types.StringNull(), "x", types.StringValue("x")},
		{"api value replaces prior", types.StringValue("old"), "new", types.StringValue("new")},
		{"empty api is null", types.StringValue("old"), "", types.StringNull()},
		{"empty api, unknown prior", types.StringUnknown(), "", types.StringNull()},
		{"configured empty string is kept", types.StringValue(""), "", types.StringValue("")},
	}
	for _, c := range cases {
		if got := stringFromAPI(c.prior, c.api); !got.Equal(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUpdatePlanFromApplicationResolvesUnknownReadFields(t *testing.T) {
	plan := ApplicationResourceModel{
		Env: types.StringUnknown(), BuildArgs: types.StringUnknown(), BuildSecrets: types.StringUnknown(),
		PreviewEnv: types.StringUnknown(), PreviewBuildArgs: types.StringUnknown(), PreviewBuildSecrets: types.StringUnknown(),
		Password: types.StringUnknown(), BuildPath: types.StringUnknown(), GithubBuildPath: types.StringUnknown(),
		GitlabBuildPath: types.StringUnknown(), BitbucketBuildPath: types.StringUnknown(), GiteaBuildPath: types.StringUnknown(),
		CustomGitBuildPath: types.StringUnknown(),
	}
	updatePlanFromApplication(&plan, &client.Application{Env: "A=1", BuildPath: "/", GitlabBuildPath: "/"})
	if plan.Env.ValueString() != "A=1" || plan.BuildPath.ValueString() != "/" || plan.GithubBuildPath.ValueString() != "/" || plan.GitlabBuildPath.ValueString() != "/" {
		t.Errorf("want API values: env=%v build_path=%v github=%v gitlab=%v", plan.Env, plan.BuildPath, plan.GithubBuildPath, plan.GitlabBuildPath)
	}
	for name, v := range map[string]types.String{
		"build_args": plan.BuildArgs, "build_secrets": plan.BuildSecrets, "preview_env": plan.PreviewEnv,
		"preview_build_args": plan.PreviewBuildArgs, "preview_build_secrets": plan.PreviewBuildSecrets,
		"password": plan.Password, "bitbucket_build_path": plan.BitbucketBuildPath,
		"gitea_build_path": plan.GiteaBuildPath, "custom_git_build_path": plan.CustomGitBuildPath,
	} {
		if !v.IsNull() {
			t.Errorf("%s: want null when the API has no value, got %v", name, v)
		}
	}

	// A planned (known) value is left as planned.
	plan = ApplicationResourceModel{Env: types.StringValue("A=2")}
	updatePlanFromApplication(&plan, &client.Application{Env: "A=2"})
	if plan.Env.ValueString() != "A=2" {
		t.Errorf("planned env changed: %v", plan.Env)
	}
}

// Leaving env out keeps Dokploy's value (the plan carries the prior one); an empty string clears it.
func TestSaveEnvironmentEmptyStringClears(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_, _ = w.Write([]byte("true"))
	}))
	defer srv.Close()
	r := &ApplicationResource{client: client.NewDokployClient(srv.URL, "test")}

	plan := ApplicationResourceModel{Env: types.StringValue(""), BuildArgs: types.StringValue("X=1"), BuildSecrets: types.StringNull()}
	if err := r.saveEnvironment("app-1", &plan); err != nil {
		t.Fatal(err)
	}
	if v, ok := body["env"]; !ok || v != "" || body["buildArgs"] != "X=1" {
		t.Fatalf("want env cleared and build args kept, got %v", body)
	}
}
