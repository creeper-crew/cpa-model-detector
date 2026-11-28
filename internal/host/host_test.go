package host

import (
	"context"
	"cpa-model-detector/internal/detector"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelsUseSpecificCredentialAndManagementAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/management/auth-files/models" || r.URL.Query().Get("name") != "account-b" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("wrong discovery request: %s %s", r.URL, r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"models":[{"id":"model-b"}]}`))
	}))
	defer srv.Close()
	h, err := New(func(context.Context, string, any, any) error { return ErrUnsupported }, srv.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	m, err := h.Models(context.Background(), detector.Source{ID: "account-b", Index: "idx-b"})
	if err != nil || len(m) != 1 || m[0].ID != "model-b" {
		t.Fatal(m, err)
	}
}
func TestPinnedStreamRequestAndTerminalCompletion(t *testing.T) {
	closed := false
	h, _ := New(func(ctx context.Context, method string, in, out any) error {
		switch method {
		case "host.auth.list":
			return assign(out, map[string]any{"files": []any{map[string]any{"id": "account-a", "auth_index": "idx-a", "provider": "codex", "name": "A"}}})
		case "host.model.execute_stream":
			b, _ := json.Marshal(in)
			var req map[string]any
			json.Unmarshal(b, &req)
			if req["auth_id"] != "account-a" || req["forced_provider"] != "codex" || req["entry_protocol"] != "openai-response" {
				t.Errorf("wrong pin: %s", b)
			}
			return assign(out, map[string]any{"status_code": 200, "stream_id": "s"})
		case "host.model.stream_read":
			return assign(out, map[string]any{"payload": []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"Ciallo\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"model-a\",\"status\":\"completed\"}}\n\n"), "done": true})
		case "host.model.stream_close":
			closed = true
			return nil
		}
		t.Fatalf("unexpected %s", method)
		return nil
	}, "http://127.0.0.1:8317", "")
	r, err := h.Execute(context.Background(), detector.Call{Source: detector.Source{ID: "account-a", Provider: "codex"}, Model: "model-a", Prompt: "ciallo", Session: "independent"})
	if err != nil || r.Text != "Ciallo" || r.PinnedAuthID != "account-a" || !closed {
		t.Fatal(r, err, closed)
	}
}
func TestRejectsIncompleteAndContentFilterResponses(t *testing.T) {
	for _, s := range []string{`data: {"choices":[{"delta":{"content":"123"},"finish_reason":"length"}]}` + "\n\n", `data: {"type":"response.output_text.delta","delta":"123"}` + "\n\n"} {
		p := streamParser{}
		p.feed([]byte(s))
		if _, err := p.reply(); err == nil {
			t.Fatal("incomplete stream accepted")
		}
	}
}

func TestIncompleteResponseRetainsRawEvidence(t *testing.T) {
	p := streamParser{}
	_ = p.feed([]byte("data: {\"model\":\"upstream-m\",\"choices\":[{\"delta\":{\"content\":\"123 42\"},\"finish_reason\":\"length\"}]}\n\n"))
	r, err := p.reply()
	if err == nil || r.Text != "123 42" || r.ResponseModel != "upstream-m" {
		t.Fatal("lost failed reply evidence", r, err)
	}
}

func TestPayloadAccompanyingStreamErrorIsRetained(t *testing.T) {
	h, _ := New(func(ctx context.Context, m string, in, out any) error {
		switch m {
		case "host.auth.list":
			return assign(out, map[string]any{"files": []any{map[string]any{"id": "a", "provider": "codex"}}})
		case "host.model.execute_stream":
			return assign(out, map[string]any{"status_code": 200, "stream_id": "s"})
		case "host.model.stream_read":
			return assign(out, map[string]any{"payload": []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial evidence\"}\n\n"), "error": "upstream disconnected", "done": true})
		case "host.model.stream_close":
			return nil
		}
		return ErrUnsupported
	}, "http://127.0.0.1:8317", "")
	r, err := h.Execute(context.Background(), detector.Call{Source: detector.Source{ID: "a", Provider: "codex"}, Model: "m", Prompt: "x"})
	if err == nil || r.Text != "partial evidence" {
		t.Fatal(r, err)
	}
}
func TestSourceDisappearingDoesNotCallModel(t *testing.T) {
	h, _ := New(func(ctx context.Context, m string, in, out any) error {
		if strings.HasPrefix(m, "host.model") {
			t.Fatal("called model for missing source")
		}
		return assign(out, map[string]any{"files": []any{}})
	}, "http://127.0.0.1:8317", "")
	if _, err := h.Execute(context.Background(), detector.Call{Source: detector.Source{ID: "missing"}, Model: "x"}); err == nil {
		t.Fatal("missing source accepted")
	}
}
func assign(out, in any) error {
	b, e := json.Marshal(in)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, out)
}
