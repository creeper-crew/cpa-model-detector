package app

import (
	"context"
	"cpa-model-detector/internal/detector"
	"cpa-model-detector/internal/host"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExistingLibrarySurvivesMissingBootstrapAfterRestart(t *testing.T) {
	bank := os.Getenv("CPA_DETECTOR_TEST_DATA")
	if bank == "" {
		t.Skip("real upstream data required")
	}
	cfg := Config{DataDir: t.TempDir(), BankDir: bank}
	rpc := func(context.Context, string, any, any) error { return host.ErrUnsupported }
	a, err := New(cfg, rpc)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := a.Library.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	version := sc.Info().Version
	a.Close()
	cfg.BankDir = filepath.Join(t.TempDir(), "removed-bootstrap")
	a, err = New(cfg, rpc)
	if err != nil {
		t.Fatal("restart incorrectly required or re-imported bootstrap bank", err)
	}
	defer a.Close()
	sc, err = a.Library.Current(context.Background())
	if err != nil || sc.Info().Version != version {
		t.Fatal("managed library replaced", err)
	}
}

func TestPublicResourceContainsNoHistoryOrCredentials(t *testing.T) {
	a := testApp(t)
	r := httptest.NewRecorder()
	a.ServeHTTP(r, httptest.NewRequest("GET", "/v0/resource/plugins/cpa-model-detector/", nil))
	if r.Code != 200 || strings.Contains(r.Body.String(), "Bearer secret") {
		t.Fatal(r.Code)
	}
	r = httptest.NewRecorder()
	a.ServeHTTP(r, httptest.NewRequest("GET", "/v0/resource/plugins/cpa-model-detector/runs", nil))
	if r.Code != 404 {
		t.Fatal("private API reachable through public resource", r.Code)
	}
}
func TestInvalidStartAndMethodAreRejected(t *testing.T) {
	a := testApp(t)
	for _, body := range []string{`{}`, `{"source_id":"x","model":"x","count":-1}`, `{"source_id":"x","model":"x","count":3,"extra":1}`} {
		r := httptest.NewRecorder()
		a.ServeHTTP(r, httptest.NewRequest("POST", APIPrefix+"start", strings.NewReader(body)))
		if r.Code != 400 {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	r := httptest.NewRecorder()
	a.ServeHTTP(r, httptest.NewRequest("GET", APIPrefix+"start", nil))
	if r.Code != 405 {
		t.Fatal(r.Code)
	}
}
func TestRegistrationOnlyExposesStaticResource(t *testing.T) {
	b, _ := json.Marshal(Registration())
	var v struct {
		Resources []struct{ Path string }
		Routes    []struct{ Method, Path, Menu string }
	}
	json.Unmarshal(b, &v)
	if len(v.Resources) != 1 || len(v.Routes) < 8 {
		t.Fatal(string(b))
	}
	if v.Resources[0].Path != "/index" {
		t.Fatal("CPA rejects root-only resource routes", v.Resources[0].Path)
	}
	for _, r := range v.Routes {
		if r.Menu != "" || !strings.HasPrefix(r.Path, "/model-detector/") {
			t.Fatal(r)
		}
	}
}
func testApp(t *testing.T) *App {
	t.Helper()
	a, err := New(Config{DataDir: t.TempDir(), ManagementURL: "http://127.0.0.1:8317"}, func(context.Context, string, any, any) error { return host.ErrUnsupported })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

func TestScheduleDeleteRestoreRetainsHistoryAndBlocksStaleEdits(t *testing.T) {
	a := testApp(t)
	config := detector.RunConfig{SourceID: "account-a", Model: "model-a", Count: 1}
	plan, err := a.Engine.PutSchedule(detector.Schedule{Name: "A", Enabled: true, Mode: "interval", IntervalMinutes: 60, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Store.SaveRun(detector.Run{ID: "history", Status: "completed", Source: detector.Source{ID: "account-a"}, Config: config, CreatedAt: time.Now(), Trigger: "schedule:" + plan.ID}); err != nil {
		t.Fatal(err)
	}
	call := func(method, endpoint, body string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		a.ServeHTTP(r, httptest.NewRequest(method, APIPrefix+endpoint, strings.NewReader(body)))
		return r
	}
	body, _ := json.Marshal(map[string]string{"id": plan.ID})
	if r := call("GET", "schedule-delete", ""); r.Code != 405 {
		t.Fatal(r.Code)
	}
	for _, invalid := range []string{`{}`, `{"id":"missing"}`, `{"id":"x","extra":true}`} {
		if r := call("POST", "schedule-delete", invalid); r.Code != 400 {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	for i := 0; i < 2; i++ {
		if r := call("POST", "schedule-delete", string(body)); r.Code != 200 {
			t.Fatal("delete", r.Code, r.Body.String())
		}
	}
	plans, _ := a.Store.Schedules()
	if len(plans) != 0 {
		t.Fatal("deleted plan still visible", plans)
	}
	a.Engine.TickSchedules()
	if _, err = a.Store.Run("history"); err != nil {
		t.Fatal("history removed", err)
	}
	stale, _ := json.Marshal(plan)
	if r := call("POST", "schedule", string(stale)); r.Code != 400 {
		t.Fatal("stale edit revived plan", r.Code)
	}
	if r := call("POST", "schedule-restore", string(body)); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body.String())
	}
	plans, _ = a.Store.Schedules()
	if len(plans) != 1 || plans[0].Enabled || plans[0].Config.SourceID != "account-a" {
		t.Fatal("restore must retain account and stay disabled", plans)
	}
	if r := call("POST", "schedule-restore", `{"id":"missing"}`); r.Code != 400 {
		t.Fatal(r.Code)
	}
	b, _ := json.Marshal(Registration())
	if !strings.Contains(string(b), "schedule-delete") || !strings.Contains(string(b), "schedule-restore") {
		t.Fatal("deletion APIs not registered")
	}
}
