package host

import (
	"bytes"
	"context"
	"cpa-model-detector/internal/detector"
	"encoding/json"
	"errors"
	"fmt"
	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var ErrUnsupported = errors.New("unsupported host callback")

type RPC func(context.Context, string, any, any) error
type Host struct {
	rpc    RPC
	base   string
	key    string
	mu     sync.RWMutex
	client *http.Client
	drain  func(string)
	now    func() time.Time
}

func New(rpc RPC, base, key string) (*Host, error) {
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("management_url 须为本机 CPA 根地址")
	}
	if u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1" {
		return nil, errors.New("management_url 仅允许本机回环地址")
	}
	return &Host{rpc: rpc, base: strings.TrimRight(base, "/"), key: key, client: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// RememberKey retains only the CPA management credential in memory, never a provider credential.
func (h *Host) RememberKey(key string) {
	if key != "" {
		h.mu.Lock()
		h.key = key
		h.mu.Unlock()
	}
}
func (h *Host) SetDrain(fn func(string)) { h.mu.Lock(); h.drain = fn; h.mu.Unlock() }
func (h *Host) drainSource(id string) {
	h.mu.RLock()
	fn := h.drain
	h.mu.RUnlock()
	if fn != nil {
		fn(id)
	}
}
func (h *Host) Ready() bool { h.mu.RLock(); defer h.mu.RUnlock(); return h.key != "" }
func (h *Host) Sources(ctx context.Context) ([]detector.Source, error) {
	var resp struct {
		Files []struct {
			ID          string `json:"id"`
			Index       string `json:"auth_index"`
			Name        string `json:"name"`
			Label       string `json:"label"`
			Provider    string `json:"provider"`
			Type        string `json:"type"`
			Disabled    bool   `json:"disabled"`
			Status      string `json:"status"`
			RuntimeOnly bool   `json:"runtime_only"`
		} `json:"files"`
	}
	if err := h.rpc(ctx, "host.auth.list", map[string]any{}, &resp); err != nil {
		return nil, errors.New("无法读取 CPA 运行时来源")
	}
	out := []detector.Source{}
	for _, s := range resp.Files {
		if s.ID == "" {
			continue
		}
		kind := "oauth"
		if s.RuntimeOnly || strings.Contains(s.Type, "key") || s.Type == "openai-compatibility" {
			kind = "api"
		}
		name := s.Label
		if name == "" {
			name = s.Name
		}
		provider := s.Provider
		if provider == "" {
			provider = s.Type
		}
		out = append(out, detector.Source{ID: s.ID, Index: s.Index, Name: name, Provider: provider, Kind: kind, Disabled: s.Disabled, Status: s.Status})
	}
	providers, err := h.providerSources(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, s := range out {
		seen[s.ID] = true
	}
	for _, s := range providers {
		if !seen[s.ID] {
			out = append(out, s)
			seen[s.ID] = true
		}
	}
	return out, nil
}
func (h *Host) Models(ctx context.Context, s detector.Source) ([]detector.Model, error) {
	var resp struct {
		Models []detector.Model `json:"models"`
	}
	err := h.rpc(ctx, "host.auth.models", map[string]any{"auth_index": s.Index}, &resp)
	if err == nil {
		for i := range resp.Models {
			resp.Models[i].Evidence = "host.auth.models"
		}
		return resp.Models, nil
	}
	h.mu.RLock()
	key := h.key
	h.mu.RUnlock()
	if key == "" {
		return nil, errors.New("CPA 8.0.29 需管理认证读取来源模型；请在插件页登录，定时重启恢复请配置 management_key_env")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", h.base+"/v0/management/auth-files/models?name="+url.QueryEscape(s.ID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	r, err := h.client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接本机 CPA 模型列表接口，请检查 management_url")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("读取来源模型失败（HTTP %d），请检查管理认证", r.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &resp); err != nil {
		return nil, errors.New("来源模型列表格式无效")
	}
	for i := range resp.Models {
		resp.Models[i].Evidence = "CPA credential registry"
	}
	return resp.Models, nil
}
func (h *Host) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}
func (h *Host) Execute(ctx context.Context, c detector.Call) (reply detector.Reply, err error) {
	defer h.drainSource(c.Source.ID)
	sources, err := h.Sources(ctx)
	if err != nil {
		return detector.Reply{}, err
	}
	found := false
	for _, s := range sources {
		if s.ID == c.Source.ID && !s.Disabled && s.Provider == c.Source.Provider {
			found = true
		}
	}
	if !found {
		return detector.Reply{}, errors.New("固定来源不可用或已变更；没有切换账号")
	}
	api := c.Protocol
	if api == "" {
		api = "chat_completions"
		if c.Source.Provider == "codex" {
			api = "responses"
		}
		if c.Source.Provider == "claude" || c.Source.Provider == "anthropic" {
			api = "messages"
		}
	}
	format := map[string]string{"responses": "openai-response", "chat_completions": "openai", "messages": "claude"}[api]
	req, err := lmfpd.BuildRequest(lmfpd.DetectConfig{BaseURL: "http://127.0.0.1/v1", APIKey: "host-managed", Model: c.Model, API: lmfpd.API(api), Effort: c.Effort}, c.Prompt)
	if err != nil {
		return detector.Reply{}, err
	}
	req.Body["tools"] = []any{}
	if api == "responses" {
		req.Body["store"] = false
	}
	body, err := json.Marshal(req.Body)
	if err != nil {
		return detector.Reply{}, err
	}
	payload := map[string]any{"entry_protocol": format, "exit_protocol": format, "model": c.Model, "stream": true, "body": body, "auth_id": c.Source.ID, "forced_provider": c.Source.Provider, "headers": map[string][]string{"Session_id": {c.Session}, "X-Session-Id": {c.Session}}, "query": map[string][]string{}}
	started := h.clock()
	timing := responseTiming{started: started}
	var finished time.Time
	defer func() {
		if finished.IsZero() {
			finished = h.clock()
		}
		timing.apply(&reply, finished)
		reply.PinnedAuthID = c.Source.ID
	}()
	var stream struct {
		StatusCode int    `json:"status_code"`
		StreamID   string `json:"stream_id"`
	}
	if err = h.rpc(ctx, "host.model.execute_stream", payload, &stream); err != nil {
		return detector.Reply{}, errors.New("固定来源模型请求失败（未自动重试或回退）")
	}
	if stream.StreamID == "" || stream.StatusCode >= 400 {
		return detector.Reply{}, fmt.Errorf("固定来源返回异常 HTTP %d", stream.StatusCode)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = h.rpc(closeCtx, "host.model.stream_close", map[string]any{"stream_id": stream.StreamID}, &struct{}{})
	}()
	p := streamParser{}
	for {
		var chunk struct {
			Payload []byte `json:"payload"`
			Error   string `json:"error"`
			Done    bool   `json:"done"`
		}
		if err = h.rpc(ctx, "host.model.stream_read", map[string]any{"stream_id": stream.StreamID}, &chunk); err != nil {
			finished = h.clock()
			return p.snapshot(), errors.New("模型响应已中断或超时")
		}
		finished = h.clock()
		beforeText := p.text.Len()
		if err = p.feed(chunk.Payload); err != nil {
			return p.snapshot(), err
		}
		timing.observe(p.text.Len() > beforeText, finished)
		if chunk.Error != "" {
			return p.snapshot(), errors.New("上游模型返回错误，任务已停止")
		}
		if chunk.Done {
			break
		}
	}
	reply, err = p.reply()
	if err != nil {
		return reply, err
	}
	reply.PinnedAuthID = c.Source.ID
	return reply, nil
}

type streamParser struct {
	pending   []byte
	prefix    []byte
	text      strings.Builder
	model, id string
	usage     json.RawMessage
	terminal  bool
	bad       bool
	bytes     int
}

func (p *streamParser) feed(b []byte) error {
	if len(p.prefix) < 2048 {
		p.prefix = append(p.prefix, b[:min(len(b), 2048-len(p.prefix))]...)
	}
	p.bytes += len(b)
	if p.bytes > 4<<20 {
		return errors.New("模型响应超出 4 MiB 限制")
	}
	p.pending = append(p.pending, b...)
	p.pending = bytes.ReplaceAll(p.pending, []byte("\r\n"), []byte("\n"))
	// Native callbacks can retain event: metadata but omit SSE blank separators.
	// Parse complete data lines and complete standalone JSON packets; retain a
	// trailing partial line for the next callback.
	for {
		index := bytes.IndexByte(p.pending, '\n')
		if index < 0 {
			break
		}
		line := bytes.TrimSpace(p.pending[:index])
		p.pending = p.pending[index+1:]
		if bytes.HasPrefix(line, []byte("data:")) {
			p.event(bytes.TrimSpace(line[5:]))
		} else if json.Valid(line) {
			p.event(line)
		}
	}
	packet := bytes.TrimSpace(p.pending)
	if bytes.HasPrefix(packet, []byte("data:")) {
		packet = bytes.TrimSpace(packet[5:])
	}
	if json.Valid(packet) || bytes.Equal(packet, []byte("[DONE]")) {
		p.event(packet)
		p.pending = nil
	}
	if bytes.HasPrefix(packet, []byte("event:")) && !bytes.Contains(packet, []byte("data:")) {
		p.pending = nil
	}

	return nil
}
func (p *streamParser) event(b []byte) {
	if string(b) == "[DONE]" {
		return
	}
	var v struct {
		Type     string          `json:"type"`
		Delta    json.RawMessage `json:"delta"`
		Model    string          `json:"model"`
		ID       string          `json:"id"`
		Usage    json.RawMessage `json:"usage"`
		Response *struct {
			Model  string          `json:"model"`
			ID     string          `json:"id"`
			Status string          `json:"status"`
			Usage  json.RawMessage `json:"usage"`
		} `json:"response"`
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Message *struct {
			Model string `json:"model"`
			ID    string `json:"id"`
		} `json:"message"`
	}
	if json.Unmarshal(b, &v) != nil {
		return
	}
	if v.Model != "" {
		p.model = v.Model
	}
	if v.ID != "" {
		p.id = v.ID
	}
	if len(v.Usage) > 0 {
		p.usage = v.Usage
	}
	if v.Response != nil {
		if v.Response.Model != "" {
			p.model = v.Response.Model
		}
		p.id = v.Response.ID
		p.usage = v.Response.Usage
	}
	switch v.Type {
	case "response.output_text.delta":
		var s string
		if json.Unmarshal(v.Delta, &s) == nil {
			p.text.WriteString(s)
		}
	case "response.completed":
		p.terminal = v.Response != nil && v.Response.Status == "completed"
	case "response.failed", "response.incomplete", "error":
		p.bad = true
	case "message_start":
		if v.Message != nil {
			p.model = v.Message.Model
			p.id = v.Message.ID
		}
	case "content_block_delta":
		var d struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(v.Delta, &d) == nil && d.Type == "text_delta" {
			p.text.WriteString(d.Text)
		}
	case "message_delta":
		var d struct {
			StopReason string `json:"stop_reason"`
		}
		if json.Unmarshal(v.Delta, &d) == nil && d.StopReason != "" {
			if d.StopReason == "end_turn" {
				p.terminal = true
			} else {
				p.bad = true
			}
		}
	}
	for _, c := range v.Choices {
		p.text.WriteString(c.Delta.Content)
		if c.FinishReason != nil {
			if *c.FinishReason == "stop" {
				p.terminal = true
			} else if *c.FinishReason != "" {
				p.bad = true
			}
		}
	}
}
func (p *streamParser) reply() (detector.Reply, error) {
	if p.bad {
		return p.snapshot(), errors.New("上游结束事件报告回答未完成或被过滤，本次不参与归因")
	}
	if !p.terminal {
		return p.snapshot(), fmt.Errorf("未收到可识别的正常结束事件（接收 %d 字节）；请检查传输与协议解析", p.bytes)
	}
	if strings.TrimSpace(p.text.String()) == "" {
		return p.snapshot(), errors.New("模型未返回文本")
	}
	return detector.Reply{Text: p.text.String(), ResponseModel: p.model, ResponseID: p.id, Usage: p.usage}, nil
}

func (p *streamParser) snapshot() detector.Reply {
	r := detector.Reply{Text: p.text.String(), ResponseModel: p.model, ResponseID: p.id, Usage: p.usage}
	if !p.terminal {
		r.ProtocolDiagnostic = string(p.prefix)
	}
	return r
}
