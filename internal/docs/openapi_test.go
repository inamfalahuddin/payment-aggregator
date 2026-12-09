package docs

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestOpenAPISpecIsValid checks the embedded spec: it parses, every operation
// declares responses, and every internal $ref points at a defined component.
func TestOpenAPISpecIsValid(t *testing.T) {
	var spec map[string]any
	if err := yaml.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("openapi.yaml does not parse: %v", err)
	}
	if v, _ := spec["openapi"].(string); !strings.HasPrefix(v, "3.") {
		t.Fatalf("unexpected openapi version %q", v)
	}

	paths, _ := spec["paths"].(map[string]any)
	if len(paths) == 0 {
		t.Fatal("spec has no paths")
	}
	methods := map[string]bool{"get": true, "post": true, "put": true, "delete": true, "patch": true}
	for path, item := range paths {
		ops, _ := item.(map[string]any)
		for method, op := range ops {
			if !methods[method] {
				continue
			}
			o, _ := op.(map[string]any)
			if _, ok := o["responses"]; !ok {
				t.Errorf("%s %s has no responses", strings.ToUpper(method), path)
			}
		}
	}

	var refs []string
	collectRefs(spec, &refs)
	for _, ref := range refs {
		if !refExists(spec, ref) {
			t.Errorf("unresolved $ref %q", ref)
		}
	}
}

func collectRefs(node any, out *[]string) {
	switch n := node.(type) {
	case map[string]any:
		for k, v := range n {
			if k == "$ref" {
				if s, ok := v.(string); ok {
					*out = append(*out, s)
				}
				continue
			}
			collectRefs(v, out)
		}
	case []any:
		for _, v := range n {
			collectRefs(v, out)
		}
	}
}

func refExists(spec map[string]any, ref string) bool {
	if !strings.HasPrefix(ref, "#/") {
		return true // external refs are not used by this spec
	}
	var cur any = spec
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		cur, ok = m[part]
		if !ok {
			return false
		}
	}
	return true
}
