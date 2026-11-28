package host

import (
	"context"
	"cpa-model-detector/internal/detector"
	"encoding/json"
	"testing"
	"time"
)

func TestExecuteRecordsTTFTAndTPSAcrossNativeStream(t *testing.T) {
	start := time.Unix(0, 0)
	now := start
	index := 0
	events := []struct {
		second int64
		packet string
	}{{1, `{"type":"response.created","response":{"status":"in_progress"}}`}, {2, `{"type":"response.output_text.delta","delta":"12"}`}, {4, `{"type":"response.output_text.delta","delta":" 34"}`}, {5, `{"type":"response.completed","response":{"status":"completed","usage":{"output_tokens":100,"output_tokens_details":{"reasoning_tokens":20}}}}`}}
	h, _ := New(func(ctx context.Context, m string, in, out any) error {
		switch m {
		case "host.auth.list":
			return assign(out, map[string]any{"files": []any{map[string]any{"id": "a", "provider": "codex"}}})
		case "host.model.execute_stream":
			return assign(out, map[string]any{"status_code": 200, "stream_id": "s"})
		case "host.model.stream_read":
			if index < len(events) {
				event := events[index]
				index++
				now = start.Add(time.Duration(event.second) * time.Second)
				return assign(out, map[string]any{"payload": []byte("data: " + event.packet), "done": false})
			}
			now = start.Add(6 * time.Second)
			return assign(out, map[string]any{"done": true})
		case "host.model.stream_close":
			now = now.Add(2 * time.Second)
			return nil
		}
		return ErrUnsupported
	}, "http://127.0.0.1:8317", "")
	h.now = func() time.Time { return now }
	r, err := h.Execute(context.Background(), detector.Call{Source: detector.Source{ID: "a", Provider: "codex"}, Model: "m", Prompt: "numbers"})
	if err != nil {
		t.Fatal(err)
	}
	if r.FirstTokenMS == nil || *r.FirstTokenMS != 2000 || r.TokensPerSecond == nil || *r.TokensPerSecond != 40 || r.DurationMS != 6000 {
		t.Fatalf("timings not recorded from stream: %+v", r)
	}
}

func TestVisibleTextTimingAndReasoningTokenExclusion(t *testing.T) {
	start := time.Unix(0, 0)
	o := responseTiming{started: start}
	o.observe(false, start.Add(time.Second))
	o.observe(true, start.Add(2*time.Second))
	o.observe(true, start.Add(4*time.Second))
	r := detector.Reply{Usage: json.RawMessage(`{"output_tokens":100,"output_tokens_details":{"reasoning_tokens":20}}`)}
	o.apply(&r, start.Add(5*time.Second))
	if r.FirstTokenMS == nil || *r.FirstTokenMS != 2000 || r.GenerationMS == nil || *r.GenerationMS != 2000 || r.TokensPerSecond == nil || *r.TokensPerSecond != 40 || r.TextOutputTokens == nil || *r.TextOutputTokens != 80 || r.DurationMS != 5000 {
		t.Fatalf("wrong timing/count: %+v", r)
	}
}
func TestBufferedReplyHasTTFTButNoInventedSpeed(t *testing.T) {
	start := time.Unix(0, 0)
	o := responseTiming{started: start}
	o.observe(true, start.Add(3*time.Second))
	r := detector.Reply{Usage: json.RawMessage(`{"completion_tokens":60}`)}
	o.apply(&r, start.Add(4*time.Second))
	if r.FirstTokenMS == nil || *r.FirstTokenMS != 3000 || r.TokensPerSecond != nil {
		t.Fatal(r)
	}
}
func TestMissingUsageDoesNotInventTokens(t *testing.T) {
	start := time.Unix(0, 0)
	o := responseTiming{started: start}
	o.observe(true, start.Add(time.Second))
	o.observe(true, start.Add(2*time.Second))
	r := detector.Reply{}
	o.apply(&r, start.Add(3*time.Second))
	if r.FirstTokenMS == nil || r.TokensPerSecond != nil || r.TextOutputTokens != nil {
		t.Fatal(r)
	}
}
func TestChatReasoningAndAnthropicUsage(t *testing.T) {
	for _, v := range []struct {
		usage  string
		tokens int64
	}{{`{"completion_tokens":90,"completion_tokens_details":{"reasoning_tokens":30}}`, 60}, {`{"output_tokens":42}`, 42}} {
		o := responseTiming{started: time.Unix(0, 0)}
		o.observe(true, time.Unix(1, 0))
		o.observe(true, time.Unix(3, 0))
		r := detector.Reply{Usage: json.RawMessage(v.usage)}
		o.apply(&r, time.Unix(4, 0))
		if r.TextOutputTokens == nil || *r.TextOutputTokens != v.tokens || r.TokensPerSecond == nil || *r.TokensPerSecond != float64(v.tokens)/2 {
			t.Fatal(r)
		}
	}
}
