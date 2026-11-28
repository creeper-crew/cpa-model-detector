package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLegacyCPAAddsIndividualProviderKeysWithoutExposingSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/management/openai-compatibility" || r.Header.Get("Authorization") != "Bearer admin" {
			t.Fatal("wrong management request")
		}
		w.Write([]byte(`{"openai-compatibility":[{"name":"Vendor A","base-url":"https://example.test/v1","api-key-entries":[{"api-key":"first-secret"},{"api-key":"second-secret"}]}]}`))
	}))
	defer server.Close()
	h, _ := New(func(ctx context.Context, m string, in, out any) error {
		return assign(out, map[string]any{"files": []any{map[string]any{"id": "oauth-a", "provider": "codex", "name": "account"}}})
	}, server.URL, "admin")
	sources, err := h.Sources(context.Background())
	if err != nil || len(sources) != 3 {
		t.Fatal(sources, err)
	}
	if sources[1].ID != "openai-compatibility:vendor a:9aacf432f327" {
		t.Fatal("credential identity differs from CPA 8.0.29", sources[1].ID)
	}
	if sources[1].Provider != "openai-compatible-vendor a" || sources[1].ID == sources[2].ID || sources[1].Kind != "api" {
		t.Fatal(sources)
	}
	raw, _ := json.Marshal(sources)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "admin") {
		t.Fatal("credentials leaked")
	}
}
