package host

import (
	"context"
	"cpa-model-detector/internal/detector"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// CPA 8.0.29 omits config-synthesized API keys from host.auth.list because
// they have neither a physical path nor runtime_only. Reproduce its documented
// StableIDGenerator over the authenticated config, never exposing the key itself.
func (h *Host) providerSources(ctx context.Context) ([]detector.Source, error) {
	h.mu.RLock()
	key := h.key
	h.mu.RUnlock()
	if key == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", h.base+"/v0/management/openai-compatibility", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	r, err := h.client.Do(req)
	if err != nil {
		return nil, errors.New("无法读取 API 供应商列表")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("读取 API 供应商失败（HTTP %d）", r.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	type entry struct {
		APIKey   string `json:"api-key"`
		ProxyURL string `json:"proxy-url"`
	}
	var response struct {
		Providers []struct {
			Name     string  `json:"name"`
			BaseURL  string  `json:"base-url"`
			Disabled bool    `json:"disabled"`
			Entries  []entry `json:"api-key-entries"`
		} `json:"openai-compatibility"`
	}
	if err = json.Unmarshal(b, &response); err != nil {
		return nil, errors.New("API 供应商列表格式无效")
	}
	out := []detector.Source{}
	counters := map[string]int{}
	for _, p := range response.Providers {
		if p.Disabled {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(p.Name))
		if name == "" {
			name = "openai-compatibility"
		}
		provider := name
		if name != "openai-compatibility" && !strings.HasPrefix(name, "openai-compatible-") {
			provider = "openai-compatible-" + name
		}
		entries := p.Entries
		if len(entries) == 0 {
			entries = []entry{{}}
		}
		for i, k := range entries {
			parts := []string{k.APIKey, p.BaseURL, k.ProxyURL}
			if len(p.Entries) == 0 {
				parts = []string{p.BaseURL}
			}
			kind := "openai-compatibility:" + name
			hasher := sha256.New()
			hasher.Write([]byte(kind))
			for _, part := range parts {
				hasher.Write([]byte{0})
				hasher.Write([]byte(strings.TrimSpace(part)))
			}
			token := hex.EncodeToString(hasher.Sum(nil))[:12]
			counterKey := kind + ":" + token
			n := counters[counterKey]
			counters[counterKey] = n + 1
			if n > 0 {
				token = fmt.Sprintf("%s-%d", token, n)
			}
			label := p.Name
			if label == "" {
				label = name
			}
			label += fmt.Sprintf(" · 凭据 %d", i+1)
			out = append(out, detector.Source{ID: kind + ":" + token, Name: label, Provider: provider, Kind: "api", Status: "active"})
		}
	}
	return out, nil
}
