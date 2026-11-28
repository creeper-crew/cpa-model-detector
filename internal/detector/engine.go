package detector

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type Engine struct {
	store      *Store
	host       Host
	library    Library
	now        func() time.Time
	mu         sync.Mutex
	scheduleMu sync.Mutex
	ctx        context.Context
	stop       context.CancelFunc
	workers    map[string]context.CancelFunc
	wg         sync.WaitGroup
	closed     bool
	LastError  string
}

func NewEngine(s *Store, h Host, l Library, now func() time.Time) (*Engine, error) {
	if now == nil {
		now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{store: s, host: h, library: l, now: now, ctx: ctx, stop: cancel, workers: map[string]context.CancelFunc{}}
	runs, err := s.ActiveRuns()
	if err != nil {
		cancel()
		return nil, err
	}
	for _, r := range runs {
		if r.Status == "prescreen" || r.Status == "sampling" || r.Status == "scoring" {
			r.Status = "interrupted"
			r.Error = "服务在请求或评分期间中断；为避免重复消耗，没有自动重发"
			r.UpdatedAt = now()
			r.FinishedAt = &r.UpdatedAt
			if err = s.SaveRun(r); err != nil {
				cancel()
				return nil, err
			}
		}
	}
	return e, nil
}
func ID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func NormalizeConfig(c RunConfig) (RunConfig, error) {
	c.SourceID = strings.TrimSpace(c.SourceID)
	c.Model = strings.TrimSpace(c.Model)
	if c.SourceID == "" || c.Model == "" {
		return c, errors.New("请选择来源和模型")
	}
	if c.Count == 0 {
		c.Count = 3
	}
	if c.Count < 1 || c.Count > 30 {
		return c, errors.New("归因次数须为 1–30；超过三次按组评分")
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 120
	}
	if c.TimeoutSeconds < 10 || c.TimeoutSeconds > 600 {
		return c, errors.New("每次请求时限须为 10–600 秒")
	}
	if c.Protocol != "" && c.Protocol != "responses" && c.Protocol != "chat_completions" && c.Protocol != "messages" {
		return c, errors.New("不支持的请求协议")
	}
	if len(c.Model) > 250 || len(c.Effort) > 40 {
		return c, errors.New("模型或推理设置过长")
	}
	return c, nil
}
func (e *Engine) Start(ctx context.Context, c RunConfig, trigger string) (Run, error) {
	c, err := NormalizeConfig(c)
	if err != nil {
		return Run{}, err
	}
	sources, err := e.host.Sources(ctx)
	if err != nil {
		return Run{}, err
	}
	var src Source
	for _, s := range sources {
		if s.ID == c.SourceID {
			src = s
			break
		}
	}
	if src.ID == "" || src.Disabled {
		return Run{}, errors.New("所选来源不存在或已禁用")
	}
	models, err := e.host.Models(ctx, src)
	if err != nil {
		return Run{}, err
	}
	found := false
	for _, m := range models {
		if m.ID == c.Model {
			found = true
		}
	}
	if !found {
		return Run{}, errors.New("该模型不在所选来源的模型列表中")
	}
	sc, err := e.library.Current(ctx)
	if err != nil {
		return Run{}, err
	}
	r := Run{ID: ID(), Source: src, Config: c, Trigger: trigger, Status: "queued", CreatedAt: e.now(), UpdatedAt: e.now(), Library: sc.Info(), Samples: []Sample{}, Analyses: []jsonRaw{}}
	for start := 0; start < c.Count; start += 3 {
		n := min(3, c.Count-start)
		qs, err := sc.Challenges(n)
		if err != nil {
			return Run{}, err
		}
		if len(qs) != n {
			return Run{}, errors.New("挑战生成数量不符")
		}
		for i, q := range qs {
			r.Samples = append(r.Samples, Sample{Group: start / 3, Index: start + i, Challenge: q, Status: "queued"})
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Run{}, errors.New("插件正在关闭")
	}
	for id := range e.workers {
		old, err := e.store.Run(id)
		if err != nil {
			return Run{}, err
		}
		if old.Source.ID == src.ID {
			return Run{}, errors.New("该来源仍在释放上一次请求，请稍后重试")
		}
	}
	active, err := e.store.ActiveRuns()
	if err != nil {
		return Run{}, err
	}
	if len(active) >= 100 {
		return Run{}, errors.New("活动任务已达上限")
	}
	for _, a := range active {
		if a.Source.ID == src.ID {
			return Run{}, errors.New("该来源已有检测任务，请等待完成或取消")
		}
	}
	err = e.store.SaveRun(r)
	return r, err
}

// jsonRaw is kept as an alias so persisted SDK JSON is never reinterpreted.
type jsonRaw = json.RawMessage

func (e *Engine) Tick() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	runs, err := e.store.ActiveRuns()
	if err != nil {
		e.LastError = err.Error()
		return
	}
	for _, r := range runs {
		if _, busy := e.workers[r.ID]; busy {
			continue
		}
		phase := ""
		if r.Status == "queued" {
			phase = "prescreen"
		}
		if r.Status == "waiting" && !e.now().Before(r.ResumeAt) {
			phase = "sampling"
		}
		if phase == "" {
			continue
		}
		r.Status = phase
		r.UpdatedAt = e.now()
		if err = e.store.SaveRun(r); err != nil {
			e.LastError = err.Error()
			continue
		}
		ctx, cancel := context.WithCancel(e.ctx)
		e.workers[r.ID] = cancel
		e.wg.Add(1)
		go e.work(ctx, r, phase)
	}
}
func (e *Engine) work(ctx context.Context, r Run, phase string) {
	defer func() { e.mu.Lock(); delete(e.workers, r.ID); e.mu.Unlock(); e.wg.Done() }()
	if phase == "prescreen" {
		reply, err := e.call(ctx, r, "ciallo", "prescreen")
		e.evidence(r.ID, func(x *Run) { x.Prescreen = reply; x.Greeting = Greeting(reply.Text) })
		if err != nil {
			e.finish(r.ID, "failed", err)
			return
		}
		e.change(r.ID, func(x *Run) {
			x.Prescreen = reply
			x.Greeting = Greeting(reply.Text)
			x.Status = "waiting"
			x.ResumeAt = e.now().Add(300 * time.Second)
		})
		return
	}
	sc, err := e.library.Get(ctx, r.Library.Version)
	if err != nil {
		e.finish(r.ID, "failed", err)
		return
	}
	for i := range r.Samples {
		if ctx.Err() != nil {
			return
		}
		r.Samples[i].Status = "running"
		e.change(r.ID, func(x *Run) { x.Samples[i].Status = "running" })
		reply, err := e.call(ctx, r, r.Samples[i].Challenge.Prompt, fmt.Sprintf("sample-%d", i))
		if err != nil {
			e.evidence(r.ID, func(x *Run) {
				x.Samples[i].Reply = reply
				x.Samples[i].Status = "failed"
				x.Samples[i].Error = err.Error()
			})
			e.finish(r.ID, "failed", err)
			return
		}
		r.Samples[i].Reply = reply
		r.Samples[i].Status = "complete"
		e.evidence(r.ID, func(x *Run) { x.Samples[i] = r.Samples[i] })
	}
	e.change(r.ID, func(x *Run) { x.Status = "scoring" })
	for start := 0; start < len(r.Samples); start += 3 {
		if ctx.Err() != nil {
			return
		}
		outputs := []Output{}
		for _, s := range r.Samples[start:min(start+3, len(r.Samples))] {
			outputs = append(outputs, Output{Text: s.Reply.Text, ExpectedCount: s.Challenge.ExpectedCount})
		}
		a, err := sc.Analyze(outputs)
		if err != nil {
			e.finish(r.ID, "failed", err)
			return
		}
		e.change(r.ID, func(x *Run) { x.Analyses = append(x.Analyses, a) })
	}
	e.finish(r.ID, "completed", nil)
}
func (e *Engine) call(ctx context.Context, r Run, prompt, phase string) (Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(r.Config.TimeoutSeconds)*time.Second)
	defer cancel()
	return e.host.Execute(ctx, Call{Source: r.Source, Model: r.Config.Model, Protocol: r.Config.Protocol, Effort: r.Config.Effort, Prompt: prompt, Session: r.ID + "-" + phase, Timeout: time.Duration(r.Config.TimeoutSeconds) * time.Second})
}
func (e *Engine) change(id string, fn func(*Run)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.store.Run(id)
	if err != nil {
		e.LastError = err.Error()
		return
	}
	if !Active(r.Status) {
		return
	}
	fn(&r)
	r.UpdatedAt = e.now()
	if err = e.store.SaveRun(r); err != nil {
		e.LastError = err.Error()
	}
}
func (e *Engine) evidence(id string, fn func(*Run)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.store.Run(id)
	if err != nil {
		e.LastError = err.Error()
		return
	}
	if r.Status == "completed" {
		return
	}
	fn(&r)
	r.UpdatedAt = e.now()
	if err = e.store.SaveRun(r); err != nil {
		e.LastError = err.Error()
	}
}
func (e *Engine) finish(id, status string, err error) {
	e.change(id, func(r *Run) {
		r.Status = status
		if err != nil {
			r.Error = err.Error()
		}
		now := e.now()
		r.FinishedAt = &now
	})
}
func (e *Engine) Cancel(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.store.Run(id)
	if err != nil {
		return err
	}
	if !Active(r.Status) {
		return errors.New("任务已经结束")
	}
	if cancel := e.workers[id]; cancel != nil {
		cancel()
	}
	r.Status = "cancelled"
	r.UpdatedAt = e.now()
	r.FinishedAt = &r.UpdatedAt
	return e.store.SaveRun(r)
}
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.stop()
	e.mu.Unlock()
	e.wg.Wait()
}
func Greeting(text string) string {
	s := strings.ToLower(strings.TrimSpace(text))
	ciallo := strings.Contains(s, "ciallo")
	ciao := strings.Contains(s, "ciao")
	if ciallo && ciao {
		return "混合问候"
	}
	if ciallo {
		return "Ciallo 问候"
	}
	if ciao {
		return "ciao（仅记录）"
	}
	if strings.ContainsAny(s, "ω∠☆⌒") {
		return "颜文字问候"
	}
	return "其他回复（仅记录）"
}
