package main

/*
#include "bridge.h"
*/
import "C"

import (
	"bytes"
	"context"
	"cpa-model-detector/internal/app"
	"cpa-model-detector/internal/rpcbridge"
	"encoding/json"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"net/http"
	"net/url"
	"reflect"
	"sync"
	"unsafe"
)

var global struct {
	sync.RWMutex
	a *app.App
	c app.Config
}
var client = rpcbridge.New(wire, 16)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}
type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(h *C.cliproxy_host_api, p *C.cliproxy_plugin_api) C.int {
	return C.bridge_init(h, p)
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, n C.size_t, out *C.cliproxy_buffer) (result C.int) {
	if out == nil {
		return 1
	}
	out.ptr = nil
	out.len = 0
	defer func() {
		if recover() != nil {
			write(out, fail("plugin_panic", "插件处理请求异常"))
			result = 1
		}
	}()
	if method == nil || uint64(n) > 8<<20 || (n > 0 && request == nil) {
		write(out, fail("bad_request", "请求无效或过大"))
		return 1
	}
	var b []byte
	if n > 0 {
		b = C.GoBytes(unsafe.Pointer(request), C.int(n))
	}
	v, err := dispatch(C.GoString(method), b)
	if err != nil {
		write(out, fail("plugin_error", err.Error()))
		return 1
	}
	raw, err := json.Marshal(v)
	if err != nil {
		write(out, fail("encoding_error", "无法编码响应"))
		return 1
	}
	res, _ := json.Marshal(envelope{OK: true, Result: raw})
	write(out, res)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, n C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	global.Lock()
	if global.a != nil {
		global.a.Close()
		global.a = nil
	}
	global.Unlock()
	client.Wait()
}

func dispatch(method string, b []byte) (any, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var req struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if len(b) > 0 {
			if err := json.Unmarshal(b, &req); err != nil {
				return nil, err
			}
		}
		var cfg app.Config
		if len(req.ConfigYAML) > 0 {
			if err := yaml.Unmarshal(req.ConfigYAML, &cfg); err != nil {
				return nil, fmt.Errorf("插件配置无效: %w", err)
			}
		}
		global.Lock()
		defer global.Unlock()
		if global.a == nil || !reflect.DeepEqual(cfg, global.c) {
			if global.a != nil {
				global.a.Close()
				global.a = nil
			}
			a, err := app.New(cfg, rpc)
			if err != nil {
				return nil, err
			}
			a.Host.SetDrain(client.Drain)
			global.a = a
			global.c = cfg
		}
		return metadata(), nil
	case "management.register":
		return app.Registration(), nil
	case "management.handle":
		var req struct {
			Method  string
			Path    string
			Headers http.Header
			Query   url.Values
			Body    []byte
		}
		if err := json.Unmarshal(b, &req); err != nil {
			return nil, err
		}
		r, err := http.NewRequest(req.Method, req.Path, bytes.NewReader(req.Body))
		if err != nil {
			return nil, err
		}
		r.URL.RawQuery = req.Query.Encode()
		r.Header = req.Headers
		global.RLock()
		defer global.RUnlock()
		if global.a == nil {
			return nil, errors.New("插件尚未初始化")
		}
		w := &recorder{header: http.Header{}}
		global.a.ServeHTTP(w, r)
		return map[string]any{"StatusCode": w.status, "Headers": w.header, "Body": w.body.Bytes()}, nil
	default:
		return nil, errors.New("unsupported plugin method")
	}
}
func metadata() any {
	return map[string]any{"schema_version": 6, "metadata": map[string]any{"Name": "cpa-model-detector", "Version": "0.1.8", "GitHubRepository": "https://github.com/creeper-crew/cpa-model-detector", "Logo": "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24'%3E%3Cpath fill='%233c5bd6' d='M4 4h16v16H4z'/%3E%3Cpath fill='white' d='M7 7h3v10H7zm7 0h3v10h-3z'/%3E%3C/svg%3E", "Author": "CPA Model Detector contributors", "ConfigFields": []map[string]any{{"Name": "data_dir", "Type": "string", "Default": "data/model-detector", "Description": "历史与任务数据库目录"}, {"Name": "management_url", "Type": "string", "Default": "http://127.0.0.1:8317", "Description": "本机 CPA 根地址"}, {"Name": "management_key_env", "Type": "string", "Default": "CPA_MANAGEMENT_KEY", "Description": "保存管理密钥的环境变量名称；不在插件数据中保存密钥"}, {"Name": "bank_dir", "Type": "string", "Description": "可选离线参考库目录"}, {"Name": "auto_update", "Type": "boolean", "Default": false, "Description": "每天更新参考指纹库"}}}, "capabilities": map[string]bool{"management_api": true}}
}

type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}
func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	return r.body.Write(b)
}
func fail(code, msg string) []byte {
	b, _ := json.Marshal(envelope{Error: &rpcError{code, msg}})
	return b
}
func write(out *C.cliproxy_buffer, b []byte) {
	if len(b) > 0 {
		out.ptr = C.CBytes(b)
		out.len = C.size_t(len(b))
	}
}
func rpc(ctx context.Context, method string, in, out any) error {
	return client.Call(ctx, method, in, out)
}
func wire(method string, b []byte) ([]byte, error) {
	m := C.CString(method)
	defer C.free(unsafe.Pointer(m))
	p := C.CBytes(b)
	defer C.free(p)
	var res C.cliproxy_buffer
	rc := C.bridge_call(m, (*C.uint8_t)(p), C.size_t(len(b)), &res)
	var raw []byte
	if res.ptr != nil {
		if uint64(res.len) <= 16<<20 {
			raw = C.GoBytes(res.ptr, C.int(res.len))
		}
		C.bridge_free(res.ptr, res.len)
	}
	if rc != 0 && len(raw) == 0 {
		return nil, errors.New("host callback failed")
	}
	return raw, nil
}
