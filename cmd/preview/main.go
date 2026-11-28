// Preview serves the actual plugin UI and APIs with an explicitly selected fixture host.
package main

import (
	"context"
	"cpa-model-detector/internal/app"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:0", "loopback preview address")
	dir := flag.String("data-dir", "data/preview", "fixture history directory")
	bank := flag.String("bank-dir", "", "offline upstream data directory")
	flag.Parse()
	h, _, err := net.SplitHostPort(*addr)
	if err != nil || h != "127.0.0.1" {
		panic("preview requires 127.0.0.1")
	}
	var fixture []struct {
		Text string `json:"text"`
	}
	if b, err := os.ReadFile(filepath.Join(*bank, "fixture.json")); err == nil {
		_ = json.Unmarshal(b, &fixture)
	}
	rpc := func(ctx context.Context, method string, in, out any) error {
		var result any
		switch method {
		case "host.auth.list":
			result = map[string]any{"files": []any{map[string]any{"id": "preview-account-a", "auth_index": "preview-idx-a", "name": "演示账号 A（模拟来源）", "provider": "openai-compatibility", "runtime_only": true}, map[string]any{"id": "preview-account-b", "auth_index": "preview-idx-b", "name": "演示供应商 B（模拟来源）", "provider": "openai-compatibility", "runtime_only": true}}}
		case "host.auth.models":
			result = map[string]any{"models": []any{map[string]any{"id": "fixture-model", "display_name": "演示模型（模拟响应）"}}}
		case "host.model.execute_stream":
			raw, _ := json.Marshal(in)
			text := "Ciallo～(∠・ω< )⌒☆"
			var req struct {
				Body []byte `json:"body"`
			}
			_ = json.Unmarshal(raw, &req)
			var body struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(req.Body, &body)
			if len(body.Messages) > 0 && body.Messages[0].Content != "ciallo" && len(fixture) > 0 {
				text = fixture[0].Text
			}
			payload := fmt.Sprintf("data: %s\n\ndata: %s\n\n", mustJSON(map[string]any{"model": "fixture-model", "choices": []any{map[string]any{"delta": map[string]any{"content": text}}}}), mustJSON(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}}}))
			result = map[string]any{"status_code": 200, "stream_id": payload}
		case "host.model.stream_read":
			b, _ := json.Marshal(in)
			var req struct {
				StreamID string `json:"stream_id"`
			}
			_ = json.Unmarshal(b, &req)
			result = map[string]any{"payload": []byte(req.StreamID), "done": true}
		case "host.model.stream_close":
			result = map[string]any{}
		default:
			return fmt.Errorf("unsupported fixture callback")
		}
		b, _ := json.Marshal(result)
		return json.Unmarshal(b, out)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		panic(err)
	}
	a, err := app.New(app.Config{DataDir: *dir, BankDir: *bank, ManagementURL: "http://" + ln.Addr().String()}, rpc)
	if err != nil {
		panic(err)
	}
	defer a.Close()
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, app.APIPrefix) && r.Header.Get("Authorization") != "Bearer demo-token" {
			http.Error(w, "unauthorized", 401)
			return
		}
		if r.URL.Path == "/v0/management/openai-compatibility" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"openai-compatibility":[]}`))
			return
		}
		a.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	fmt.Printf("FIXTURE PREVIEW ONLY http://%s%s key=demo-token\n", ln.Addr(), app.ResourcePath)
	go server.Serve(ln)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
}
func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
