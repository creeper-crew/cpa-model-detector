package detector

import (
	"context"
	"encoding/json"
	"time"
)

type Source struct {
	ID       string `json:"id"`
	Index    string `json:"auth_index"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Kind     string `json:"kind"`
	Disabled bool   `json:"disabled"`
	Status   string `json:"status"`
}
type Model struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	Evidence    string `json:"evidence"`
}
type RunConfig struct {
	SourceID       string `json:"source_id"`
	Model          string `json:"model"`
	Count          int    `json:"count"`
	Protocol       string `json:"protocol"`
	Effort         string `json:"effort"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}
type Call struct {
	Source                                   Source
	Model, Protocol, Effort, Prompt, Session string
	Timeout                                  time.Duration
}
type Reply struct {
	FirstTokenMS       *float64        `json:"first_token_ms,omitempty"`
	GenerationMS       *float64        `json:"generation_ms,omitempty"`
	TokensPerSecond    *float64        `json:"tokens_per_second,omitempty"`
	OutputTokens       *int64          `json:"output_tokens,omitempty"`
	TextOutputTokens   *int64          `json:"text_output_tokens,omitempty"`
	TokenCountScope    string          `json:"token_count_scope,omitempty"`
	ProtocolDiagnostic string          `json:"protocol_diagnostic,omitempty"`
	Text               string          `json:"text"`
	ResponseModel      string          `json:"response_model,omitempty"`
	ResponseID         string          `json:"response_id,omitempty"`
	Usage              json.RawMessage `json:"usage,omitempty"`
	DurationMS         int64           `json:"duration_ms"`
	PinnedAuthID       string          `json:"pinned_auth_id,omitempty"`
}
type Challenge struct {
	Prompt        string `json:"prompt"`
	ExpectedCount int    `json:"expected_count"`
}
type Output struct {
	Text          string
	ExpectedCount int
}
type LibraryInfo struct {
	Version string   `json:"version"`
	BuiltAt string   `json:"built_at"`
	Models  []string `json:"models"`
	SHA256  string   `json:"sha256"`
}
type Scorer interface {
	Info() LibraryInfo
	Challenges(int) ([]Challenge, error)
	Analyze([]Output) (json.RawMessage, error)
}
type Library interface {
	Current(context.Context) (Scorer, error)
	Get(context.Context, string) (Scorer, error)
}
type Host interface {
	Sources(context.Context) ([]Source, error)
	Models(context.Context, Source) ([]Model, error)
	Execute(context.Context, Call) (Reply, error)
}
type Sample struct {
	Group     int       `json:"group"`
	Index     int       `json:"index"`
	Challenge Challenge `json:"challenge"`
	Reply     Reply     `json:"reply"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
}
type Run struct {
	ID         string            `json:"id"`
	Source     Source            `json:"source"`
	Config     RunConfig         `json:"config"`
	Trigger    string            `json:"trigger"`
	Status     string            `json:"status"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
	ResumeAt   time.Time         `json:"resume_at"`
	Prescreen  Reply             `json:"prescreen"`
	Greeting   string            `json:"greeting"`
	Library    LibraryInfo       `json:"library"`
	Samples    []Sample          `json:"samples"`
	Analyses   []json.RawMessage `json:"analyses"`
	Error      string            `json:"error,omitempty"`
}

func Active(status string) bool {
	switch status {
	case "queued", "prescreen", "waiting", "sampling", "scoring":
		return true
	}
	return false
}
