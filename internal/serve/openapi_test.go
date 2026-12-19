package serve

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The document and the routes must agree: a call added without its entry,
// or an entry left for a call that went, fails here.
func TestTheOpenAPIDocumentListsEveryPublicRoute(t *testing.T) {
	var doc struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		t.Fatalf("openapi.json does not parse: %v", err)
	}
	documented := []string{}
	for path, methods := range doc.Paths {
		for method := range methods {
			documented = append(documented, strings.ToUpper(method)+" "+path)
		}
	}
	route := regexp.MustCompile(`HandleFunc\("(GET|POST|DELETE|PUT) (/v1/[^"]+)"`)
	routed := []string{"GET " + eventsPath, "GET " + eventsPath + "/snapshot"}
	for _, file := range []string{"serve.go", "library.go", "openapi.go"} {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range route.FindAllStringSubmatch(string(body), -1) {
			routed = append(routed, m[1]+" "+m[2])
		}
	}
	slices.Sort(documented)
	slices.Sort(routed)
	if !slices.Equal(documented, routed) {
		t.Fatalf("documented:\n%s\nrouted:\n%s", strings.Join(documented, "\n"), strings.Join(routed, "\n"))
	}
}

func TestTheOpenAPIDocumentIsServed(t *testing.T) {
	h := Handler(&fakeBackend{}, Options{Clients: OneToken(token)})
	code, body := call(t, h, "GET", "/v1/openapi.json", "", nil)
	if code != 200 || body["openapi"] != "3.1.0" {
		t.Fatalf("%d %v", code, body["openapi"])
	}
}
