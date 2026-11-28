package rpcbridge

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLateOpenedStreamIsClosedBeforeSourceDrain(t *testing.T) {
	opened := make(chan struct{})
	release := make(chan struct{})
	closed := make(chan struct{})
	c := New(func(method string, b []byte) ([]byte, error) {
		if method == "host.model.execute_stream" {
			close(opened)
			<-release
			return []byte(`{"ok":true,"result":{"stream_id":"late","status_code":200}}`), nil
		}
		if method == "host.model.stream_close" {
			close(closed)
			return []byte(`{"ok":true,"result":{}}`), nil
		}
		return nil, errors.New("unexpected")
	}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "host.model.execute_stream", map[string]any{"auth_id": "a"}, &struct{}{}) }()
	<-opened
	cancel()
	if !errors.Is(<-done, context.Canceled) {
		t.Fatal("cancel not returned")
	}
	drained := make(chan struct{})
	go func() { c.Drain("a"); close(drained) }()
	select {
	case <-drained:
		t.Fatal("source released while native open still active")
	default:
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("late stream orphaned")
	}
	select {
	case <-drained:
	case <-time.After(time.Second):
		t.Fatal("drain stuck")
	}
	c.Wait()
}
func TestCloseCanRunWhenRegularSlotsAreSaturated(t *testing.T) {
	reading := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	c := New(func(method string, b []byte) ([]byte, error) {
		if method == "host.model.stream_read" {
			close(reading)
			<-release
		}
		if method == "host.model.stream_close" {
			once.Do(func() { close(release) })
		}
		return []byte(`{"ok":true,"result":{}}`), nil
	}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "host.model.stream_read", map[string]any{}, &struct{}{}) }()
	<-reading
	cancel()
	<-done
	closeCtx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := c.Call(closeCtx, "host.model.stream_close", map[string]string{"stream_id": "s"}, &struct{}{}); err != nil {
		t.Fatal("cleanup starved", err)
	}
	c.Wait()
}
func TestRPCDecodesResultAndDoesNotExposeHostSecrets(t *testing.T) {
	c := New(func(string, []byte) ([]byte, error) {
		return []byte(`{"ok":false,"error":{"message":"secret upstream token"}}`), nil
	}, 1)
	err := c.Call(context.Background(), "x", map[string]any{}, &json.RawMessage{})
	if err == nil || err.Error() == "secret upstream token" {
		t.Fatal(err)
	}
	c.Wait()
}
