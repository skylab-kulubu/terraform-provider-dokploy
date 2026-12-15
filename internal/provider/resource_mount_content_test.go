package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The generated import configuration writes null for sensitive attributes. A file mount's content must therefore be
// optional and computed and read from the API: otherwise an imported file mount plans to drop its content.
func TestMountSchemaContentIsReadFromAPI(t *testing.T) {
	resp := &resource.SchemaResponse{}
	(&MountResource{}).Schema(context.Background(), resource.SchemaRequest{}, resp)
	a, ok := resp.Schema.Attributes["content"].(schema.StringAttribute)
	if !ok {
		t.Fatal("content: not a string attribute")
	}
	if !a.Optional || !a.Computed || !a.Sensitive || len(a.PlanModifiers) == 0 {
		t.Fatalf("content: optional=%v computed=%v sensitive=%v modifiers=%d", a.Optional, a.Computed, a.Sensitive, len(a.PlanModifiers))
	}
}

func TestMountContent(t *testing.T) {
	cases := []struct {
		name  string
		prior types.String
		api   string
		want  types.String
	}{
		{"imported file mount", types.StringNull(), "server {}", types.StringValue("server {}")},
		{"changed in Dokploy", types.StringValue("old"), "new", types.StringValue("new")},
		{"volume mount has no content", types.StringNull(), "", types.StringNull()},
		{"configured empty string kept", types.StringValue(""), "", types.StringValue("")},
		{"unknown after create", types.StringUnknown(), "", types.StringNull()},
	}
	for _, c := range cases {
		if got := mountContent(c.prior, c.api); !got.Equal(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
