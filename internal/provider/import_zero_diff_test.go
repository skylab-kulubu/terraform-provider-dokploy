package provider

// Import round trip against a fake Dokploy API: every resource is imported with an import block, its configuration is
// generated from what Read put in state (plan -generate-config-out), and the plan must be a pure import (no-op).
// On top of the no-op plan, every non-empty field of the Dokploy response must be present in the imported state, so a
// field the provider forgets to read fails the test even when it happens not to produce a diff. Only identifiers and
// dates may have no attribute, and each test case lists its own.
//
// The responses in testdata/import are synthetic: written by hand from the database schema and routers of Dokploy
// v0.30.7, not recorded from a running server. The fake API answers GET only; any other request fails the test, so an import can never
// write.
//
// These tests need Terraform >= 1.5 or OpenTofu (import blocks with generated configuration). They run when
// TF_ACC_TERRAFORM_PATH points at a binary, or under TF_ACC with a terraform binary on PATH; otherwise they are
// skipped instead of downloading Terraform. With OpenTofu set TF_ACC_PROVIDER_HOST=registry.opentofu.org.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"unicode"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

type fakeDokployAPI struct {
	apps, postgres, redis, mounts map[string]map[string]any
	writes                        atomic.Int64
}

func loadRecord(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "import", name))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

// field is a string field of a sample response.
func field(t *testing.T, rec map[string]any, key string) string {
	t.Helper()
	s, ok := rec[key].(string)
	if !ok {
		t.Fatalf("sample response: %s is not a string", key)
	}
	return s
}

// nested is the i-th object of a list field of a sample response (mounts, domains).
func nested(t *testing.T, rec map[string]any, key string, i int) map[string]any {
	t.Helper()
	l, ok := rec[key].([]any)
	if !ok || i >= len(l) {
		t.Fatalf("sample response: %s has no element %d", key, i)
	}
	m, ok := l[i].(map[string]any)
	if !ok {
		t.Fatalf("sample response: %s[%d] is not an object", key, i)
	}
	return m
}

func newFakeDokployAPI(t *testing.T) (*fakeDokployAPI, string) {
	t.Helper()
	f := &fakeDokployAPI{apps: map[string]map[string]any{}, postgres: map[string]map[string]any{},
		redis: map[string]map[string]any{}, mounts: map[string]map[string]any{}}
	for _, name := range []string{"application-docker.json", "application-github.json", "application-nulls.json"} {
		a := loadRecord(t, name)
		f.apps[field(t, a, "applicationId")] = a
		mounts, _ := a["mounts"].([]any)
		for i := range mounts {
			mt := nested(t, a, "mounts", i)
			f.mounts[field(t, mt, "mountId")] = mt
		}
	}
	for _, suffix := range []string{"", "-defaults"} {
		pg := loadRecord(t, "postgres"+suffix+".json")
		f.postgres[field(t, pg, "postgresId")] = pg
		rd := loadRecord(t, "redis"+suffix+".json")
		f.redis[field(t, rd, "redisId")] = rd
	}
	traefik := map[string]string{}
	for id, a := range f.apps {
		traefik[id] = "http:\n  routers:\n    " + field(t, a, "appName") + "-router-1:\n      rule: Host(`example.com`)\n"
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			f.writes.Add(1)
			http.Error(w, "read-only fake", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		var v any
		found := func(m map[string]map[string]any, id string) {
			if rec, ok := m[id]; ok {
				v = rec
			}
		}
		switch r.URL.Path {
		case "/application.one":
			found(f.apps, q.Get("applicationId"))
		case "/application.readTraefikConfig":
			if c, ok := traefik[q.Get("applicationId")]; ok {
				v = c
			}
		case "/mounts.one":
			found(f.mounts, q.Get("mountId"))
		case "/postgres.one":
			found(f.postgres, q.Get("postgresId"))
		case "/redis.one":
			found(f.redis, q.Get("redisId"))
		}
		if v == nil {
			http.Error(w, `{"message":"Service not found","code":"NOT_FOUND"}`, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(func() {
		srv.Close()
		if n := f.writes.Load(); n > 0 {
			t.Errorf("import sent %d non-GET request(s) to Dokploy", n)
		}
	})
	return f, srv.URL
}

func skipWithoutTerraform(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" && os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC_TERRAFORM_PATH to a Terraform >= 1.5 or OpenTofu binary to run the import round trip")
	}
}

// Dokploy fields whose provider attribute is not the snake_case form of the field name.
var dokployFieldAttribute = map[string]string{
	"dockerfile":                 "dockerfile_path",
	"isPreviewDeploymentsActive": "preview_deployments_enabled",
	"customGitSSHKeyId":          "custom_git_ssh_key_id",
}

func snakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// relation: a nested object or a list of objects (Dokploy embeds related rows); these are other resources.
func relation(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		return true
	case []any:
		for _, e := range x {
			if _, ok := e.(map[string]any); !ok {
				return false
			}
		}
		return len(x) > 0
	}
	return false
}

// unreadFields lists the non-empty fields of a Dokploy record that the imported state does not carry: without any
// attribute (unless listed in noAttribute) or with an attribute that stayed empty. A field listed in noAttribute that
// has an attribute is reported as well, so the lists cannot go stale.
func unreadFields(record, before map[string]any, noAttribute ...string) []string {
	var problems []string
	keys := make([]string, 0, len(record))
	for k := range record {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := record[k]
		swarm := strings.HasSuffix(k, "Swarm")
		if emptyValue(v) || (!swarm && relation(v)) {
			continue
		}
		attr, ok := dokployFieldAttribute[k]
		if !ok {
			attr = snakeCase(k)
		}
		got, inSchema := before[attr]
		if listed := contains(noAttribute, k); listed || !inSchema {
			switch {
			case listed && inSchema:
				problems = append(problems, fmt.Sprintf("%s: has an attribute (%s), remove it from the list", k, attr))
			case !listed:
				problems = append(problems, fmt.Sprintf("%s: no attribute (%s)", k, attr))
			}
			continue
		}
		if emptyValue(got) {
			problems = append(problems, fmt.Sprintf("%s: not read into %s", k, attr))
			continue
		}
		if swarm && relation(v) {
			// The provider keeps Swarm settings as JSON strings; compare them by meaning.
			var decoded any
			s, _ := got.(string)
			if err := json.Unmarshal([]byte(s), &decoded); err != nil || !reflect.DeepEqual(decoded, v) {
				problems = append(problems, fmt.Sprintf("%s: %s differs from the API", k, attr))
			}
		}
	}
	return problems
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

type importedFieldsCheck struct {
	address string
	record  map[string]any
	// identifiers are IDs and dates that are not configuration (the resource ID is the id attribute).
	identifiers []string
}

func (c importedFieldsCheck) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.address || rc.Change == nil {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		if p := unreadFields(c.record, before, c.identifiers...); len(p) > 0 {
			resp.Error = errors.New(c.address + ": " + strings.Join(p, "; "))
		}
		return
	}
	resp.Error = fmt.Errorf("%s: not in the plan", c.address)
}

func providerConfig(host string) string {
	return fmt.Sprintf("provider \"dokploy\" {\n  host    = %q\n  api_key = \"test\"\n}\n", host)
}

func importRoundTrip(t *testing.T, address, id string, check importedFieldsCheck) {
	t.Helper()
	_, host := newFakeDokployAPI(t)
	check.address = address
	resource.UnitTest(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:          providerConfig(host),
			ResourceName:    address,
			ImportState:     true,
			ImportStateKind: resource.ImportBlockWithID,
			ImportStateId:   id,
			GenerateConfig:  true,
			ImportPlanChecks: resource.ImportPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop), check},
			},
		}},
	})
}

func TestImportRoundTripDockerApplication(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_application.test", "app-docker",
		importedFieldsCheck{record: loadRecord(t, "application-docker.json"), identifiers: []string{"applicationId"}})
}

func TestImportRoundTripGithubApplication(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_application.test", "app-github",
		importedFieldsCheck{record: loadRecord(t, "application-github.json"), identifiers: []string{"applicationId"}})
}

// Columns that are nullable in Dokploy although they have a default (dockerfile, triggerType, build paths …).
func TestImportRoundTripApplicationWithNulls(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_application.test", "app-nulls",
		importedFieldsCheck{record: loadRecord(t, "application-nulls.json"), identifiers: []string{"applicationId"}})
}

func TestImportRoundTripFileMount(t *testing.T) {
	skipWithoutTerraform(t)
	m := nested(t, loadRecord(t, "application-docker.json"), "mounts", 0)
	importRoundTrip(t, "dokploy_mount.test", "mnt-file",
		// applicationId is read into service_id.
		importedFieldsCheck{record: m, identifiers: []string{"mountId", "applicationId"}})
}

func TestImportRoundTripVolumeMount(t *testing.T) {
	skipWithoutTerraform(t)
	m := nested(t, loadRecord(t, "application-docker.json"), "mounts", 1)
	importRoundTrip(t, "dokploy_mount.test", "mnt-volume",
		importedFieldsCheck{record: m, identifiers: []string{"mountId", "applicationId"}})
}

// Every setting of the domain is filled.
func TestImportRoundTripDomain(t *testing.T) {
	skipWithoutTerraform(t)
	d := nested(t, loadRecord(t, "application-docker.json"), "domains", 0)
	importRoundTrip(t, "dokploy_domain.test", "application:app-docker:dom-1",
		importedFieldsCheck{record: d, identifiers: []string{"domainId", "createdAt", "uniqueConfigKey"}})
}

// A disabled domain with Dokploy's defaults.
func TestImportRoundTripDomainDefaults(t *testing.T) {
	skipWithoutTerraform(t)
	d := nested(t, loadRecord(t, "application-docker.json"), "domains", 1)
	importRoundTrip(t, "dokploy_domain.test", "application:app-docker:dom-2",
		importedFieldsCheck{record: d, identifiers: []string{"domainId", "createdAt", "uniqueConfigKey"}})
}

// Every setting of the instance is filled, including all Swarm settings.
func TestImportRoundTripPostgres(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_postgres.test", "pg-1",
		importedFieldsCheck{record: loadRecord(t, "postgres.json"), identifiers: []string{"postgresId", "createdAt"}})
}

func TestImportRoundTripPostgresDefaults(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_postgres.test", "pg-2",
		importedFieldsCheck{record: loadRecord(t, "postgres-defaults.json"), identifiers: []string{"postgresId", "createdAt"}})
}

// Every setting of the instance is filled, including all Swarm settings.
func TestImportRoundTripRedis(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_redis.test", "rd-1",
		importedFieldsCheck{record: loadRecord(t, "redis.json"), identifiers: []string{"redisId", "createdAt"}})
}

func TestImportRoundTripRedisDefaults(t *testing.T) {
	skipWithoutTerraform(t)
	importRoundTrip(t, "dokploy_redis.test", "rd-2",
		importedFieldsCheck{record: loadRecord(t, "redis-defaults.json"), identifiers: []string{"redisId", "createdAt"}})
}

// The field check itself, without Terraform: a provider that forgets a field must fail it.
func TestUnreadFieldsDetectsMissingFields(t *testing.T) {
	record := map[string]any{
		"applicationId": "a", "env": "A=1", "dockerfile": "Dockerfile", "createdAt": "2026",
		"updateConfigSwarm": map[string]any{"Parallelism": float64(1)}, "domains": []any{map[string]any{"x": 1}},
		"previewHttps": false, "description": nil,
	}
	before := map[string]any{
		"env": nil, "dockerfile_path": "Dockerfile", "update_config_swarm": `{"Parallelism":2}`,
		"preview_https": false, "description": nil,
	}
	got := unreadFields(record, before, "applicationId", "dockerfile")
	want := []string{
		"createdAt: no attribute (created_at)",
		"dockerfile: has an attribute (dockerfile_path), remove it from the list",
		"env: not read into env",
		"updateConfigSwarm: update_config_swarm differs from the API",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
