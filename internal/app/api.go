package app

import (
	"cpa-model-detector/internal/detector"
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const APIPrefix = "/v0/management/model-detector/"
const ResourcePath = "/v0/resource/plugins/cpa-model-detector/index"

//go:embed web/*
var assets embed.FS

func Registration() any {
	routes := []map[string]string{}
	for _, p := range []string{"state", "sources", "models", "runs", "run", "schedules"} {
		routes = append(routes, map[string]string{"Method": "GET", "Path": "/model-detector/" + p})
	}
	for _, p := range []string{"start", "cancel", "schedule", "schedule-delete", "schedule-restore", "library-update", "settings"} {
		routes = append(routes, map[string]string{"Method": "POST", "Path": "/model-detector/" + p})
	}
	return map[string]any{"routes": routes, "resources": []map[string]string{{"Path": "/index", "Menu": "模型检测与历史", "Description": "按来源检测模型、查看历史与定时任务"}}}
}
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Path == ResourcePath || r.URL.Path == "/v0/resource/plugins/cpa-model-detector/" {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		html, _ := assets.ReadFile("web/index.html")
		js, _ := assets.ReadFile("web/app.js")
		css, _ := assets.ReadFile("web/style.css")
		page := strings.ReplaceAll(string(html), "/*APP_CSS*/", string(css))
		page = strings.ReplaceAll(page, "/*APP_JS*/", string(js))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'")
		_, _ = io.WriteString(w, page)
		return
	}
	if !strings.HasPrefix(r.URL.Path, APIPrefix) {
		http.NotFound(w, r)
		return
	}
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if key != r.Header.Get("Authorization") {
		a.Host.RememberKey(key)
	}
	op := strings.TrimPrefix(r.URL.Path, APIPrefix)
	wanted := "GET"
	switch op {
	case "start", "cancel", "schedule", "schedule-delete", "schedule-restore", "library-update", "settings":
		wanted = "POST"
	}
	if r.Method != wanted {
		problem(w, 405, "请求方法不支持")
		return
	}
	ctx := r.Context()
	switch op {
	case "state":
		state := map[string]any{"version": "0.1.8", "management_ready": a.Host.Ready(), "wait_seconds": 300, "max_count": 30}
		sc, err := a.Library.Current(ctx)
		if err == nil {
			state["library"] = sc.Info()
		} else {
			state["library_error"] = err.Error()
		}
		a.mu.Lock()
		state["updating"] = a.updating
		state["update_error"] = a.updateError
		state["auto_update"] = a.autoUpdate
		a.mu.Unlock()
		send(w, 200, state)
	case "sources":
		v, err := a.Host.Sources(ctx)
		respond(w, v, err)
	case "models":
		sources, err := a.Host.Sources(ctx)
		if err != nil {
			problem(w, 502, err.Error())
			return
		}
		for _, s := range sources {
			if s.ID == r.URL.Query().Get("source_id") {
				v, err := a.Host.Models(ctx, s)
				respond(w, v, err)
				return
			}
		}
		problem(w, 404, "来源不存在")
	case "runs":
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset < 0 {
			problem(w, 400, "历史分页参数无效")
			return
		}
		runs, err := a.Store.RunsPage(r.URL.Query().Get("source_id"), r.URL.Query().Get("model"), limit, offset)
		if err != nil {
			problem(w, 500, "无法读取历史")
			return
		}
		for i := range runs {
			runs[i].Prescreen.Text = ""
			runs[i].Samples = nil
		}
		send(w, 200, runs)
	case "run":
		v, err := a.Store.Run(r.URL.Query().Get("id"))
		if err != nil {
			problem(w, 404, "历史记录不存在")
			return
		}
		if r.URL.Query().Get("export") == "1" {
			w.Header().Set("Content-Disposition", `attachment; filename="model-detector-history.json"`)
		}
		send(w, 200, v)
	case "start":
		var c detector.RunConfig
		if !decode(w, r, &c) {
			return
		}
		v, err := a.Engine.Start(ctx, c, "manual")
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		send(w, 201, v)
	case "cancel":
		var v struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &v) {
			return
		}
		if err := a.Engine.Cancel(v.ID); err != nil {
			problem(w, 400, err.Error())
			return
		}
		send(w, 200, map[string]bool{"ok": true})
	case "schedules":
		v, err := a.Store.Schedules()
		respond(w, v, err)
	case "schedule":
		var v detector.Schedule
		if !decode(w, r, &v) {
			return
		}
		v, err := a.Engine.PutSchedule(v)
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		send(w, 200, v)
	case "schedule-delete", "schedule-restore":
		var v struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &v) {
			return
		}
		if op == "schedule-delete" {
			if err := a.Engine.DeleteSchedule(v.ID); err != nil {
				problem(w, 400, err.Error())
				return
			}
			send(w, 200, map[string]bool{"ok": true})
		} else {
			restored, err := a.Engine.RestoreSchedule(v.ID)
			if err != nil {
				problem(w, 400, err.Error())
				return
			}
			send(w, 200, restored)
		}
	case "library-update":
		if err := a.UpdateLibrary(); err != nil {
			problem(w, 409, err.Error())
			return
		}
		send(w, 202, map[string]bool{"updating": true})
	case "settings":
		var v struct {
			AutoUpdate bool `json:"auto_update"`
		}
		if !decode(w, r, &v) {
			return
		}
		if err := a.setAuto(v.AutoUpdate); err != nil {
			problem(w, 500, "无法保存设置")
			return
		}
		send(w, 200, v)
	default:
		problem(w, 404, "接口不存在")
	}
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		problem(w, 400, "请求 JSON 无效或含未知字段")
		return false
	}
	if d.Decode(&struct{}{}) != io.EOF {
		problem(w, 400, "请求包含多余内容")
		return false
	}
	return true
}
func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, message string) {
	send(w, status, map[string]string{"error": message})
}
func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		problem(w, 502, err.Error())
		return
	}
	send(w, 200, v)
}
