package host

import (
	"cpa-model-detector/internal/detector"
	"encoding/json"
	"time"
)

// Timings measure arrival at the plugin, including CPA transport/buffering.
// Only visible text starts TTFT; metadata and reasoning-only events do not.
type responseTiming struct{ started, firstText, lastText time.Time }

func (o *responseTiming) observe(hasText bool, at time.Time) {
	if !hasText {
		return
	}
	if o.firstText.IsZero() {
		o.firstText = at
	}
	o.lastText = at
}
func (o responseTiming) apply(r *detector.Reply, finished time.Time) {
	r.DurationMS = finished.Sub(o.started).Milliseconds()
	if !o.firstText.IsZero() {
		v := float64(o.firstText.Sub(o.started)) / float64(time.Millisecond)
		r.FirstTokenMS = &v
	}
	var u struct {
		Output        *int64 `json:"output_tokens"`
		Completion    *int64 `json:"completion_tokens"`
		OutputDetails *struct {
			Reasoning *int64 `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
		CompletionDetails *struct {
			Reasoning *int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	}
	if json.Unmarshal(r.Usage, &u) == nil {
		tokens := u.Output
		reasoning := (*int64)(nil)
		if u.OutputDetails != nil {
			reasoning = u.OutputDetails.Reasoning
		}
		if tokens == nil {
			tokens = u.Completion
			if u.CompletionDetails != nil {
				reasoning = u.CompletionDetails.Reasoning
			}
		}
		if tokens != nil && *tokens >= 0 {
			r.OutputTokens = tokens
			count := *tokens
			r.TokenCountScope = "upstream_output"
			if reasoning != nil && *reasoning >= 0 && *reasoning <= count {
				count -= *reasoning
				r.TokenCountScope = "visible_output"
			}
			r.TextOutputTokens = &count
		}
	}
	if !o.firstText.IsZero() && o.lastText.After(o.firstText) {
		ms := float64(o.lastText.Sub(o.firstText)) / float64(time.Millisecond)
		r.GenerationMS = &ms
		if r.TextOutputTokens != nil {
			tps := float64(*r.TextOutputTokens) / (ms / 1000)
			r.TokensPerSecond = &tps
		}
	}
}
