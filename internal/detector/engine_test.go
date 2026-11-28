package detector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fixtureHost struct {
	mu    sync.Mutex
	calls []Call
	fail  bool
}

func (h *fixtureHost) Sources(context.Context) ([]Source, error) {
	return []Source{{ID: "account-a", Index: "idx-a", Name: "A", Provider: "codex"}, {ID: "account-b", Name: "B", Provider: "codex"}}, nil
}
func (h *fixtureHost) Models(context.Context, Source) ([]Model, error) {
	return []Model{{ID: "model-a"}}, nil
}
func (h *fixtureHost) Execute(ctx context.Context, c Call) (Reply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, c)
	if h.fail {
		return Reply{}, errors.New("upstream failed")
	}
	return Reply{Text: "ciao", ResponseModel: "model-a"}, nil
}
func (h *fixtureHost) count() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.calls) }

type fixtureScorer struct{}

func (fixtureScorer) Info() LibraryInfo {
	return LibraryInfo{Version: "test-version", BuiltAt: "2026-11-03", Models: []string{"model-a"}}
}
func (fixtureScorer) Challenges(n int) ([]Challenge, error) {
	r := make([]Challenge, n)
	for i := range r {
		r[i] = Challenge{Prompt: "numbers", ExpectedCount: 300}
	}
	return r, nil
}
func (fixtureScorer) Analyze(o []Output) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"decision": "partial", "used_outputs": len(o), "probability": nil, "prediction": "model-a"})
}

type fixtureLibrary struct{}

func (fixtureLibrary) Current(context.Context) (Scorer, error)     { return fixtureScorer{}, nil }
func (fixtureLibrary) Get(context.Context, string) (Scorer, error) { return fixtureScorer{}, nil }

func setup(t *testing.T) (*Engine, *Store, *fixtureHost, *time.Time) {
	t.Helper()
	s, e := OpenStore(filepath.Join(t.TempDir(), "history.db"))
	if e != nil {
		t.Fatal(e)
	}
	h := &fixtureHost{}
	now := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	en, e := NewEngine(s, h, fixtureLibrary{}, func() time.Time { return now })
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { en.Close(); s.Close() })
	return en, s, h, &now
}
func settle(t *testing.T, e *Engine, id, status string) Run {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		r, err := e.store.Run(id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == status {
			return r
		}
		time.Sleep(time.Millisecond * 5)
	}
	r, _ := e.store.Run(id)
	t.Fatalf("wanted %s, got %s: %s", status, r.Status, r.Error)
	return Run{}
}
func TestCiaoContinuesOnlyAfterFiveMinutesWithPinnedSource(t *testing.T) {
	e, _, h, now := setup(t)
	r, err := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a", Count: 1}, "manual")
	if err != nil {
		t.Fatal(err)
	}
	e.Tick()
	r = settle(t, e, r.ID, "waiting")
	if r.Prescreen.Text != "ciao" {
		t.Fatal(r.Prescreen)
	}
	*now = now.Add(299 * time.Second)
	e.Tick()
	if h.count() != 1 {
		t.Fatal("attribution ran early")
	}
	*now = now.Add(time.Second)
	e.Tick()
	r = settle(t, e, r.ID, "completed")
	if h.count() != 2 || len(r.Analyses) != 1 {
		t.Fatal(r)
	}
	for _, c := range h.calls {
		if c.Source.ID != "account-a" || c.Model != "model-a" {
			t.Fatal("source/model changed", c)
		}
	}
}
func TestGroupingAndSourceExclusion(t *testing.T) {
	e, _, _, _ := setup(t)
	r, err := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a", Count: 7}, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Samples) != 7 || r.Samples[6].Group != 2 {
		t.Fatal(r.Samples)
	}
	if _, err = e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a"}, "manual"); err == nil {
		t.Fatal("overlapping source accepted")
	}
	if _, err = e.Start(context.Background(), RunConfig{SourceID: "account-b", Model: "model-a"}, "manual"); err != nil {
		t.Fatal(err)
	}
}
func TestCancelWaitNeverSendsAttribution(t *testing.T) {
	e, _, h, now := setup(t)
	r, _ := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a"}, "manual")
	e.Tick()
	settle(t, e, r.ID, "waiting")
	if err := e.Cancel(r.ID); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	e.Tick()
	settle(t, e, r.ID, "cancelled")
	if h.count() != 1 {
		t.Fatal("cancelled run called upstream")
	}
}
func TestRecoveryKeepsWaitButInterruptsInflight(t *testing.T) {
	e, s, _, now := setup(t)
	r, _ := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a"}, "manual")
	e.Tick()
	r = settle(t, e, r.ID, "waiting")
	r2 := r
	r2.ID = "inflight"
	r2.Source.ID = "account-b"
	r2.Status = "sampling"
	if err := s.SaveRun(r2); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e2, err := NewEngine(s, &fixtureHost{}, fixtureLibrary{}, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	rr, _ := s.Run(r.ID)
	ri, _ := s.Run("inflight")
	if rr.Status != "waiting" || !rr.ResumeAt.Equal(r.ResumeAt) || ri.Status != "interrupted" {
		t.Fatal(rr, ri)
	}
}
func TestMissingModelNeverCallsUpstream(t *testing.T) {
	e, _, h, _ := setup(t)
	_, err := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "not-in-source"}, "manual")
	if err == nil || h.count() != 0 {
		t.Fatal("missing model accepted")
	}
}
func TestHistorySurvivesReopenAndFilters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	r := Run{ID: "r1", Source: Source{ID: "a"}, Config: RunConfig{Model: "m"}, Status: "completed", CreatedAt: time.Now(), Prescreen: Reply{Text: "Ciallo <script>"}}
	if err = s.SaveRun(r); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Runs("a", "m", 20)
	if err != nil || len(got) != 1 || got[0].Prescreen.Text != r.Prescreen.Text {
		t.Fatal(got, err)
	}
	none, _ := s.Runs("b", "", 20)
	if len(none) != 0 {
		t.Fatal(none)
	}
}

func TestHistoryCanReadBeyondNewestPage(t *testing.T) {
	_, s, _, _ := setup(t)
	for i := 0; i < 105; i++ {
		r := Run{ID: fmt.Sprintf("r-%03d", i), Source: Source{ID: "a"}, Config: RunConfig{Model: "m"}, Status: "completed", CreatedAt: time.Date(2026, 11, 3, 0, 0, i, 0, time.UTC)}
		if err := s.SaveRun(r); err != nil {
			t.Fatal(err)
		}
	}
	older, err := s.RunsPage("a", "m", 100, 100)
	if err != nil || len(older) != 5 || older[0].ID != "r-004" || older[4].ID != "r-000" {
		t.Fatal(older, err)
	}
}

type drainingHost struct {
	fixtureHost
	entered chan struct{}
	release chan struct{}
}

func (h *drainingHost) Execute(ctx context.Context, c Call) (Reply, error) {
	close(h.entered)
	<-h.release
	return Reply{}, ctx.Err()
}
func TestCancelledSourceStaysLockedUntilWorkerDrains(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := &drainingHost{entered: make(chan struct{}), release: make(chan struct{})}
	e, err := NewEngine(s, h, fixtureLibrary{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	r, err := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a"}, "manual")
	if err != nil {
		t.Fatal(err)
	}
	e.Tick()
	<-h.entered
	if err = e.Cancel(r.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a"}, "manual")
	close(h.release)
	if err == nil {
		t.Fatal("cancel released source before native cleanup")
	}
}

type partialHost struct {
	fixtureHost
	calls int
}

func (h *partialHost) Execute(ctx context.Context, c Call) (Reply, error) {
	h.calls++
	if h.calls == 1 {
		return Reply{Text: "ciao"}, nil
	}
	return Reply{Text: "123 42", ResponseModel: "upstream-m"}, errors.New("incomplete reply")
}
func TestFailedSampleRetainsPartialReplyInHistory(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	e, err := NewEngine(s, &partialHost{}, fixtureLibrary{}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	r, err := e.Start(context.Background(), RunConfig{SourceID: "account-a", Model: "model-a", Count: 1}, "manual")
	if err != nil {
		t.Fatal(err)
	}
	e.Tick()
	settle(t, e, r.ID, "waiting")
	now = now.Add(301 * time.Second)
	e.Tick()
	r = settle(t, e, r.ID, "failed")
	if r.Samples[0].Reply.Text != "123 42" || r.Samples[0].Reply.ResponseModel != "upstream-m" {
		t.Fatal(r.Samples[0])
	}
	if len(r.Analyses) != 0 {
		t.Fatal("failed sample was scored")
	}
}
