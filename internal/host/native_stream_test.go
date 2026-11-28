package host

import (
	"strings"
	"testing"
)

func TestNativeCallbackEventWithoutSSEBlankLine(t *testing.T) {
	for _, prefix := range []string{"data: ", ""} {
		p := streamParser{}
		for _, event := range []string{`{"type":"response.output_text.delta","delta":"Ciallo"}`, `{"type":"response.completed","response":{"status":"completed","model":"gpt-6-astra"}}`} {
			if err := p.feed([]byte(prefix + event)); err != nil {
				t.Fatal(err)
			}
		}
		r, err := p.reply()
		if err != nil || r.Text != "Ciallo" {
			t.Fatal("native callback events lost", r, err)
		}
	}
}
func TestIncompleteTransportIsNotReportedAsRefusal(t *testing.T) {
	p := streamParser{}
	_ = p.feed([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"))
	_, err := p.reply()
	if err == nil || strings.Contains(err.Error(), "拒答") || strings.Contains(err.Error(), "内容过滤") {
		t.Fatal(err)
	}
}

func TestNativeCallbackEventHeadersWithoutBlankLine(t *testing.T) {
	p := streamParser{}
	for _, s := range []string{"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Ciallo\"}\n", "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n"} {
		_ = p.feed([]byte(s))
	}
	r, err := p.reply()
	if err != nil || r.Text != "Ciallo" {
		t.Fatal(r, err)
	}
}
