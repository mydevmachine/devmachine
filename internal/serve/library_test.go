package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

type libraryBackend struct{ fakeBackend }

func (libraryBackend) Config(context.Context) (any, error) {
	return map[string]any{"domain": "example.com"}, nil
}
func (libraryBackend) Boards(context.Context) (any, error) { return []string{"home"}, nil }
func (libraryBackend) Widgets(context.Context) (any, error) {
	return map[string]any{"widgets": []string{}}, nil
}
func (libraryBackend) Apps(context.Context) (any, error) {
	return map[string]any{"apps": []string{}}, nil
}
func (libraryBackend) WidgetContract() any { return map[string]any{"format": 1} }
func (libraryBackend) AppContract() any    { return map[string]any{"format": 1} }

func TestTheLibraryIsServedOnlyByABackendThatHasIt(t *testing.T) {
	h := Handler(&libraryBackend{}, Options{Clients: OneToken(token)})
	for _, path := range []string{"/v1/config", "/v1/boards", "/v1/widgets", "/v1/apps", "/v1/widgets/contract", "/v1/apps/contract"} {
		if code, body := call(t, h, "GET", path, "", nil); code != http.StatusOK {
			t.Fatalf("GET %s = %d %v", path, code, body)
		}
	}
	if _, body := call(t, h, "GET", "/v1/boards", "", nil); body["boards"] == nil {
		t.Fatalf("boards = %v", body)
	}
	plain := Handler(&fakeBackend{}, Options{Clients: OneToken(token)})
	req := httptest.NewRequest("GET", "/v1/boards", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a backend without a library answered %d", rec.Code)
	}
	if code, _ := call(t, h, "GET", "/v1/boards", "", map[string]string{"Authorization": "Bearer wrong-token-wrong-token"}); code != http.StatusUnauthorized {
		t.Fatalf("an unknown token read the boards: %d", code)
	}
}
