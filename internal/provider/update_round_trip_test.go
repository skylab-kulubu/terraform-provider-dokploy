package provider

// Update round trip of a docker application with Terraform or OpenTofu against a fake Dokploy that keeps what is written:
// import, change one setting at a time, and check what reached Dokploy. The test framework also requires an empty plan
// after every step that does not expect otherwise.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// Fields that Dokploy requires in a write; it answers 400 without them. Every other endpoint fails the test.
var dokployRequiredFields = map[string][]string{
	"application.update":             {"applicationId"},
	"application.saveDockerProvider": {"applicationId", "dockerImage", "username", "password", "registryUrl"},
	"application.saveEnvironment":    {"applicationId", "env", "buildArgs", "buildSecrets", "createEnvFile"},
	"application.delete":             {"applicationId"},
}

type writtenRequest struct {
	endpoint string
	body     map[string]any
}

// writableDokploy is a fake Dokploy with one application.
type writableDokploy struct {
	mu     sync.Mutex
	app    map[string]any // nil after it is deleted
	writes []writtenRequest
}

func (d *writableDokploy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	endpoint := strings.TrimPrefix(r.URL.Path, "/")
	fail := func(status int, code, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
	}
	id := r.URL.Query().Get("applicationId")
	var body map[string]any
	if r.Method == http.MethodPost {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(http.StatusBadRequest, "BAD_REQUEST", "Input validation failed")
			return
		}
		d.writes = append(d.writes, writtenRequest{endpoint, body})
		required, ok := dokployRequiredFields[endpoint]
		if !ok {
			fail(http.StatusNotFound, "NOT_FOUND", "Not found")
			return
		}
		for _, f := range required {
			if _, ok := body[f]; !ok {
				fail(http.StatusBadRequest, "BAD_REQUEST", "Input validation failed")
				return
			}
		}
		id, _ = body["applicationId"].(string)
	}
	if d.app == nil || id != d.app["applicationId"] {
		fail(http.StatusNotFound, "NOT_FOUND", "Service not found")
		return
	}
	var v any = true
	switch endpoint {
	case "application.one":
		v = d.app
	case "application.readTraefikConfig":
		v = "http: {}\n"
	case "application.update", "application.saveEnvironment":
		maps.Copy(d.app, body)
	case "application.saveDockerProvider":
		maps.Copy(d.app, body)
		d.app["sourceType"] = "docker"
	case "application.delete":
		d.app = nil
	default:
		fail(http.StatusNotFound, "NOT_FOUND", "Not found")
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// set changes the application the way a release does, outside Terraform.
func (d *writableDokploy) set(values map[string]any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	maps.Copy(d.app, values)
}

// takeWrites returns the writes since the last call.
func (d *writableDokploy) takeWrites() []writtenRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	w := d.writes
	d.writes = nil
	return w
}

func (d *writableDokploy) value(field string) any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.app[field]
}

// betweenPlanAndApply runs after the plan was made and before it is applied.
type betweenPlanAndApply func()

func (f betweenPlanAndApply) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	f()
}

func TestUpdateRoundTripDockerApplication(t *testing.T) {
	skipWithoutTerraform(t)
	const address, image, env = "dokploy_application.test", "ghcr.io/example/web:", "NODE_ENV=production\nSECRET=${{vault.web}}"
	d := &writableDokploy{app: loadRecord(t, "application-docker.json")}
	d.set(map[string]any{"env": env})
	srv := httptest.NewServer(d)
	defer srv.Close()

	config := func(title, tag, env string) string {
		return providerConfig(srv.URL) + fmt.Sprintf(`
resource "dokploy_application" "test" {
  environment_id     = "env-1"
  name               = "web"
  title              = %s
  source_type        = "docker"
  docker_image       = %q
  env                = %s
  memory_limit       = 268435456
  memory_reservation = 134217728
}
`, title, image+tag, hclString(env))
	}
	// wrote checks which endpoints were written, in order, and that application.update carried no image or environment.
	wrote := func(endpoints ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			var got []string
			for _, w := range d.takeWrites() {
				got = append(got, w.endpoint)
				if w.endpoint != "application.update" {
					continue
				}
				for _, f := range []string{"dockerImage", "username", "password", "registryUrl", "env", "buildArgs", "buildSecrets", "createEnvFile"} {
					if v, ok := w.body[f]; ok {
						return fmt.Errorf("application.update sent %s = %v", f, v)
					}
				}
			}
			if !slices.Equal(got, endpoints) {
				return fmt.Errorf("written: %q, want %q", got, endpoints)
			}
			return nil
		}
	}
	has := func(values map[string]any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			for f, want := range values {
				if got := d.value(f); !reflect.DeepEqual(got, want) {
					return fmt.Errorf("%s in Dokploy = %#v, want %#v", f, got, want)
				}
			}
			return nil
		}
	}
	action := func(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, a)}}
	}
	released := env + "\nRELEASE=2"

	resource.UnitTest(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if err := wrote("application.delete")(nil); err != nil {
				return err
			}
			if d.app != nil {
				return fmt.Errorf("the application is still in Dokploy")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{ // Import: nothing is written.
				Config:           config("null", "1.4.2", env) + "import {\n  to = " + address + "\n  id = \"app-docker\"\n}\n",
				ConfigPlanChecks: action(plancheck.ResourceActionNoop),
				Check:            wrote(),
			},
			{ // Another setting changes while a release writes a newer image and environment: both survive.
				Config: config(`"Web"`, "1.4.2", env),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					betweenPlanAndApply(func() { d.set(map[string]any{"dockerImage": image + "1.5.0", "env": released}) }),
				}},
				Check: resource.ComposeTestCheckFunc(
					wrote("application.update"),
					has(map[string]any{"title": "Web", "dockerImage": image + "1.5.0", "env": released}),
				),
				ExpectNonEmptyPlan: true, // The configuration still has the older image and environment.
			},
			{ // The configuration catches up: nothing to do.
				Config:           config(`"Web"`, "1.5.0", released),
				ConfigPlanChecks: action(plancheck.ResourceActionNoop),
				Check:            wrote(),
			},
			{ // A new image leaves the environment alone.
				Config:           config(`"Web"`, "1.6.0", released),
				ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
				Check: resource.ComposeTestCheckFunc(
					wrote("application.update", "application.saveDockerProvider"),
					has(map[string]any{"title": "Web", "sourceType": "docker", "dockerImage": image + "1.6.0", "env": released}),
				),
			},
			{ // A new environment leaves the image alone.
				Config:           config(`"Web"`, "1.6.0", env),
				ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
				Check: resource.ComposeTestCheckFunc(
					wrote("application.update", "application.saveEnvironment"),
					has(map[string]any{"dockerImage": image + "1.6.0", "env": env, "createEnvFile": true, "memoryLimit": "268435456",
						"networkIds": []any{"net-1"}, "detachDokployNetwork": true}),
				),
			},
		},
	})
}

// hclString quotes s for a configuration; ${ would start a template.
func hclString(s string) string {
	return strings.ReplaceAll(fmt.Sprintf("%q", s), "${", "$${")
}
