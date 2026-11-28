"""Exercise the shipped native C ABI with fixture host callbacks and real offline scoring.

No real CPA instance, credential or model endpoint is used. The fixture database's
waiting deadline is advanced after asserting its real 300-second duration.
"""
import argparse
import base64
import ctypes as C
import datetime as dt
import http.server
import json
import pathlib
import re
import sqlite3
import tempfile
import threading
import time


class Buffer(C.Structure):
    _fields_ = [("ptr", C.c_void_p), ("len", C.c_size_t)]


CALL = C.CFUNCTYPE(C.c_int, C.c_void_p, C.c_char_p, C.c_void_p, C.c_size_t, C.POINTER(Buffer))
FREE = C.CFUNCTYPE(None, C.c_void_p, C.c_size_t)
PCALL = C.CFUNCTYPE(C.c_int, C.c_char_p, C.c_void_p, C.c_size_t, C.POINTER(Buffer))
SHUTDOWN = C.CFUNCTYPE(None)


class HostAPI(C.Structure):
    _fields_ = [("abi_version", C.c_uint32), ("host_ctx", C.c_void_p), ("call", CALL), ("free", FREE)]


class PluginAPI(C.Structure):
    _fields_ = [("abi_version", C.c_uint32), ("call", PCALL), ("free", FREE), ("shutdown", SHUTDOWN)]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("library", type=pathlib.Path)
    parser.add_argument("--bank-dir", type=pathlib.Path, required=True)
    args = parser.parse_args()
    fixture = json.loads((args.bank_dir / "fixture.json").read_text(encoding="utf-8"))[0]
    retained, calls, streams = {}, [], {}

    @CALL
    def callback(_, method, ptr, length, out):
        method = method.decode()
        req = json.loads(C.string_at(ptr, length))
        response = {"ok": True, "result": {}}
        try:
            if method == "host.auth.list":
                response["result"] = {"files": [{"id": f"source-{s}", "auth_index": f"idx-{s}", "name": f"Account {s}", "provider": "openai-compatibility", "runtime_only": True} for s in ("a", "b")]}
            elif method == "host.auth.models":
                response = {"ok": False, "error": {"code": "unsupported", "message": "unsupported host callback"}}
            elif method == "host.model.execute_stream":
                assert req["auth_id"] == "source-a", "credential changed"
                assert req["forced_provider"] == "openai-compatibility"
                assert req["model"] == "fixture-model"
                body = json.loads(base64.b64decode(req["body"]))
                assert body.get("tools") == []
                prompt = body["messages"][-1]["content"]
                if isinstance(prompt, list):
                    prompt = "".join(p.get("text", "") for p in prompt)
                text = "ciao" if prompt == "ciallo" else fixture["text"]
                calls.append({"auth_id": req["auth_id"], "prompt": prompt[:50]})
                stream_id = str(len(calls))
                stream = 'data: ' + json.dumps({"model": "fixture-model", "choices": [{"delta": {"content": text}, "finish_reason": None}]}) + '\n\n'
                stream += 'data: ' + json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]}) + '\n\ndata: [DONE]\n\n'
                streams[stream_id] = stream.encode()
                response["result"] = {"status_code": 200, "stream_id": stream_id}
            elif method == "host.model.stream_read":
                response["result"] = {"payload": base64.b64encode(streams[req["stream_id"]]).decode(), "done": True}
            elif method == "host.model.stream_close":
                streams.pop(req["stream_id"], None)
            else:
                raise AssertionError(method)
        except Exception as exc:
            response = {"ok": False, "error": {"code": "fixture_assertion", "message": str(exc)}}
        raw = json.dumps(response).encode()
        buf = C.create_string_buffer(raw)
        addr = C.addressof(buf)
        retained[addr] = buf
        out.contents.ptr, out.contents.len = addr, len(raw)
        return 0

    @FREE
    def free(ptr, length):
        retained.pop(ptr, None)

    class Models(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            assert self.headers.get("Authorization") == "Bearer fixture-key"
            if self.path == "/v0/management/openai-compatibility":
                raw = b'{"openai-compatibility":[]}'
            else:
                assert "name=source-a" in self.path
                raw = b'{"models":[{"id":"fixture-model"}]}'
            self.send_response(200)
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Models)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    lib = C.CDLL(str(args.library.resolve()))
    lib.cliproxy_plugin_init.argtypes = [C.POINTER(HostAPI), C.POINTER(PluginAPI)]
    host, plugin = HostAPI(1, None, callback, free), PluginAPI()
    assert lib.cliproxy_plugin_init(C.byref(host), C.byref(plugin)) == 0

    def rpc(method, obj):
        raw = json.dumps(obj).encode()
        buf = C.create_string_buffer(raw)
        result = Buffer()
        code = plugin.call(method.encode(), C.cast(buf, C.c_void_p), len(raw), C.byref(result))
        body = C.string_at(result.ptr, result.len)
        plugin.free(result.ptr, result.len)
        decoded = json.loads(body)
        assert code == 0 and decoded["ok"], decoded
        return decoded["result"]

    def api(op, body=None, query=None):
        result = rpc("management.handle", {"Method": "POST" if body is not None else "GET", "Path": "/v0/management/model-detector/" + op, "Headers": {"Authorization": ["Bearer fixture-key"]}, "Query": {k: [str(v)] for k, v in (query or {}).items()}, "Body": base64.b64encode(json.dumps(body).encode()).decode() if body is not None else ""})
        data = json.loads(base64.b64decode(result["Body"]))
        assert result["StatusCode"] < 400, data
        return data

    def wait(run_id, wanted):
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            r = api("run", query={"id": run_id})
            if r["status"] == wanted:
                return r
            assert r["status"] not in ("failed", "interrupted"), r.get("error")
            time.sleep(.1)
        raise AssertionError("timeout waiting for " + wanted)

    with tempfile.TemporaryDirectory(prefix="cpa-native-smoke-") as directory:
        config = {"data_dir": directory, "bank_dir": str(args.bank_dir.resolve()), "management_url": f"http://127.0.0.1:{server.server_port}"}
        registration = {"config_yaml": base64.b64encode(json.dumps(config).encode()).decode()}
        try:
            metadata = rpc("plugin.register", registration)
            assert metadata["schema_version"] == 6
            for field in ("Name", "Version", "Author", "GitHubRepository"):
                assert metadata["metadata"].get(field), "CPA requires metadata " + field
            routes = rpc("management.register", {})
            assert len(routes["resources"]) == 1 and routes["resources"][0]["Path"] == "/index" and all(not x.get("Menu") for x in routes["routes"])
            assert len(api("sources")) == 2
            run = api("start", {"source_id": "source-a", "model": "fixture-model", "count": 1})
            run = wait(run["id"], "waiting")
            resume = dt.datetime.fromisoformat(re.sub(r"(\.\d{6})\d+(?=[+-]|Z|$)", r"\1", run["resume_at"]).replace("Z", "+00:00"))
            assert 290 < (resume - dt.datetime.now(dt.timezone.utc)).total_seconds() <= 301
            assert len(calls) == 1 and run["prescreen"]["text"] == "ciao"
            # Advance the fixture's persisted deadline; the production wait remains 300 s.
            with sqlite3.connect(pathlib.Path(directory) / "history.db") as db:
                current = json.loads(db.execute("SELECT body FROM runs WHERE id=?", (run["id"],)).fetchone()[0])
                current["resume_at"] = "2020-01-01T00:00:00Z"
                db.execute("UPDATE runs SET body=? WHERE id=? AND status='waiting'", (json.dumps(current).encode(), run["id"]))
            db.close()
            run = wait(run["id"], "completed")
            assert len(calls) == 2
            assert run["analyses"][0]["decision"] == "partial"
            assert run["analyses"][0]["probability"] is None
            assert len(run["analyses"][0]["results"]) >= 30
            assert api("runs", query={"source_id": "source-a", "model": "fixture-model"})[0]["id"] == run["id"]
            plugin.shutdown()
            rpc("plugin.register", registration)
            assert api("run", query={"id": run["id"]})["samples"][0]["reply"]["text"]
            assert len(calls) == 2, "restart replayed model request"
            print(json.dumps({"ok": True, "native_abi": 1, "schema": 6, "pinned_source": "source-a", "prescreen": "ciao", "wait_seconds_asserted": 300, "fixture_deadline_advanced": True, "model_requests": len(calls), "history_reopened": True, "single_sample_probability": None, "candidates": len(run["analyses"][0]["results"])}))
        finally:
            plugin.shutdown()
            server.shutdown()


if __name__ == "__main__":
    main()
