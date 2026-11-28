package scoring

import (
	"context"
	"cpa-model-detector/internal/detector"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingVersionNeverLoadsCurrentInstead(t *testing.T) {
	m := New(t.TempDir(), nil)
	if _, err := m.Get(context.Background(), "../wrong"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := m.Current(context.Background()); err == nil {
		t.Fatal("fabricated scoring without data")
	}
}
func TestRealUpstreamSingleSampleHasNoProbability(t *testing.T) {
	path := os.Getenv("CPA_DETECTOR_TEST_DATA")
	if path == "" {
		t.Skip("set CPA_DETECTOR_TEST_DATA for real upstream fixtures")
	}
	m := New(t.TempDir(), nil)
	info, err := m.Import(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Get(context.Background(), info.Version)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(path, "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture []struct {
		Text          string `json:"text"`
		ExpectedCount int    `json:"expected_count"`
	}
	if err = json.Unmarshal(b, &fixture); err != nil {
		t.Fatal(err)
	}
	a, err := s.Analyze([]detector.Output{{Text: fixture[0].Text, ExpectedCount: fixture[0].ExpectedCount}})
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Decision    string   `json:"decision"`
		Probability *float64 `json:"probability"`
		Results     []any    `json:"results"`
	}
	if err = json.Unmarshal(a, &v); err != nil {
		t.Fatal(err)
	}
	if v.Decision != "partial" || v.Probability != nil || len(v.Results) < 30 {
		t.Fatalf("bad one-sample output: %s", a)
	}
	qs, err := s.Challenges(3)
	if err != nil || len(qs) != 3 || strings.TrimSpace(qs[0].Prompt) == "" {
		t.Fatal(qs, err)
	}
	_ = m
}

func TestBadImportCannotOverwriteExistingVersion(t *testing.T) {
	path := os.Getenv("CPA_DETECTOR_TEST_DATA")
	if path == "" {
		t.Skip("real data required")
	}
	root := t.TempDir()
	m := New(root, nil)
	info, err := m.Import(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	bad := t.TempDir()
	bin, _ := os.ReadFile(filepath.Join(path, "shared_detector.bin"))
	os.WriteFile(filepath.Join(bad, "shared_detector.bin"), bin, 0600)
	os.WriteFile(filepath.Join(bad, "unified_bank.json"), []byte(`{"built_at":"wrong","models":[]}`), 0600)
	if _, err = m.Import(context.Background(), bad); err == nil {
		t.Error("invalid bank accepted via memory cache")
	}
	fresh := New(root, nil)
	if _, err = fresh.Get(context.Background(), info.Version); err != nil {
		t.Fatal("existing version was corrupted", err)
	}
}
