// Package rpcbridge owns asynchronous native host calls, late stream cleanup and drain barriers.
package rpcbridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

type Wire func(string, []byte) ([]byte, error)
type counter struct {
	n    int
	done chan struct{}
}
type Client struct {
	wire           Wire
	slots, control chan struct{}
	wg             sync.WaitGroup
	mu             sync.Mutex
	sources        map[string]*counter
	streams        map[string]string
}
type result struct {
	raw []byte
	err error
}
type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func New(wire Wire, capacity int) *Client {
	if capacity < 1 {
		capacity = 16
	}
	return &Client{wire: wire, slots: make(chan struct{}, capacity), control: make(chan struct{}, 4), sources: map[string]*counter{}, streams: map[string]string{}}
}
func (c *Client) begin(method string, b []byte) string {
	var p struct {
		AuthID   string `json:"auth_id"`
		StreamID string `json:"stream_id"`
	}
	_ = json.Unmarshal(b, &p)
	c.mu.Lock()
	defer c.mu.Unlock()
	owner := p.AuthID
	if owner == "" {
		owner = c.streams[p.StreamID]
	}
	if owner != "" {
		v := c.sources[owner]
		if v == nil {
			v = &counter{done: make(chan struct{})}
			c.sources[owner] = v
		}
		v.n++
	}
	return owner
}
func (c *Client) end(owner string) {
	if owner == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.sources[owner]
	v.n--
	if v.n == 0 {
		delete(c.sources, owner)
		close(v.done)
	}
}
func (c *Client) Drain(owner string) {
	c.mu.Lock()
	v := c.sources[owner]
	c.mu.Unlock()
	if v != nil {
		<-v.done
	}
}
func (c *Client) Wait() { c.wg.Wait() }
func (c *Client) Call(ctx context.Context, method string, in, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	slots := c.slots
	if method == "host.model.stream_close" {
		slots = c.control
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	owner := c.begin(method, b)
	done := make(chan result)
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() { <-slots }()
		defer c.end(owner)
		raw, err := c.wire(method, b)
		r := result{raw, err}
		streamID := ""
		if method == "host.model.execute_stream" && err == nil {
			var e envelope
			if json.Unmarshal(raw, &e) == nil && e.OK {
				var v struct {
					StreamID string `json:"stream_id"`
				}
				if json.Unmarshal(e.Result, &v) == nil {
					streamID = v.StreamID
				}
			}
			if streamID != "" {
				c.mu.Lock()
				c.streams[streamID] = owner
				c.mu.Unlock()
			}
		}
		if method == "host.model.stream_close" && err == nil {
			var req struct {
				StreamID string `json:"stream_id"`
			}
			_ = json.Unmarshal(b, &req)
			c.mu.Lock()
			delete(c.streams, req.StreamID)
			c.mu.Unlock()
		}
		select {
		case done <- r:
		case <-ctx.Done():
			if streamID != "" {
				closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = c.Call(closeCtx, "host.model.stream_close", map[string]string{"stream_id": streamID}, &struct{}{})
				cancel()
			}
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-done:
		if r.err != nil {
			return r.err
		}
		var e envelope
		if json.Unmarshal(r.raw, &e) != nil {
			return errors.New("host callback response invalid")
		}
		if !e.OK {
			if e.Error != nil && strings.Contains(strings.ToLower(e.Error.Message), "unsupported") {
				return errors.New("unsupported host callback")
			}
			return errors.New("host callback failed")
		}
		if out != nil {
			return json.Unmarshal(e.Result, out)
		}
		return nil
	}
}
