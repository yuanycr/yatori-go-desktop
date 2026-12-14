package mobilecore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"yatori-go-desktop/service"
)

func TestResponseEnvelopeSuccess(t *testing.T) {
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(ok(map[string]string{"hello": "world"})), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true {
		t.Fatalf("ok = %v, want true", got["ok"])
	}
	if got["error"] != "" {
		t.Fatalf("error = %q, want empty", got["error"])
	}
	if got["code"] != "" {
		t.Fatalf("code = %q, want empty", got["code"])
	}
}

func TestResponseEnvelopeFailure(t *testing.T) {
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(fail(CodeUnsupported, "not ready")), &got); err != nil {
		t.Fatal(err)
	}
	if got["ok"] != false {
		t.Fatalf("ok = %v, want false", got["ok"])
	}
	if got["data"] != nil {
		t.Fatalf("data = %v, want nil", got["data"])
	}
	if got["error"] != "not ready" {
		t.Fatalf("error = %q", got["error"])
	}
	if got["code"] != CodeUnsupported {
		t.Fatalf("code = %q", got["code"])
	}
}

func TestInitAndConfigRoundTrip(t *testing.T) {
	dir, err := os.MkdirTemp("", "yatori-mobilecore-*")
	if err != nil {
		t.Fatal(err)
	}
	if !mustOK(Init(dir)) {
		t.Fatal("Init failed")
	}
	state.Lock()
	gotWorkers := state.maxWorkers
	state.Unlock()
	if gotWorkers != desktopMaxConcurrentAccountTasks {
		t.Fatalf("default maxWorkers = %d, want %d", gotWorkers, desktopMaxConcurrentAccountTasks)
	}
	if !mustOK(SaveConfigJSON(`{"setting":{"maxWorkers":3}}`)) {
		t.Fatal("SaveConfigJSON failed")
	}
	var resp struct {
		OK   bool                   `json:"ok"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal([]byte(GetConfigJSON()), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK {
		t.Fatal("GetConfigJSON returned failure")
	}
	if _, ok := resp.Data["setting"]; !ok {
		t.Fatalf("setting missing: %#v", resp.Data)
	}
}

func mustOK(raw string) bool {
	var resp struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal([]byte(raw), &resp)
	return resp.OK
}

func TestMobileSessionLogs(t *testing.T) {
	dir := t.TempDir()
	if !mustOK(Init(dir)) {
		t.Fatal("Init")
	}
	t.Cleanup(func() { state.Lock(); defer state.Unlock(); _ = state.hub.Close(); state.hub = service.NewLogHub() })
	const marker = "offline-test-marker"
	if !mustOK(SaveConfigJSON(`{"setting":{"basicSetting":{"logOutFileSw":1,"logLevel":"DEBUG"}}}`)) {
		t.Fatal("save log settings")
	}
	pushTaskLog("fixture", marker+" token=fixture_secret")
	for _, sub := range []string{"assets/log", "debug/logs"} {
		files, _ := filepath.Glob(filepath.Join(dir, sub, "*.log"))
		var all string
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			all += string(b)
		}
		if !strings.Contains(all, marker) || strings.Contains(all, "fixture_secret") {
			t.Fatalf("invalid file output in %s", sub)
		}
	}
	state.Lock()
	_ = state.hub.Close()
	state.hub = service.NewLogHub()
	state.Unlock()
	if !mustOK(Init(dir)) || !strings.Contains(GetRecentLogsJSON(100), marker) {
		t.Fatal("history missing after reopening")
	}
	if !mustOK(SaveConfigJSON(`{"setting":{"basicSetting":{"logOutFileSw":0}}}`)) {
		t.Fatal("disable")
	}
	pushLog("system", "memory-only-marker")
	files, _ := filepath.Glob(filepath.Join(dir, "assets", "log", "*.log"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || strings.Contains(string(b), "memory-only-marker") {
			t.Fatal("unexpected write with log switch off")
		}
	}
}

func TestProbeTraceInRecentAndExport(t *testing.T) {
	if !mustOK(Init(t.TempDir())) {
		t.Fatal("init")
	}
	t.Cleanup(func() { state.Lock(); defer state.Unlock(); _ = state.hub.Close(); state.hub = service.NewLogHub() })
	for _, tc := range []struct {
		raw, want string
		ok        bool
	}{
		{`{"answer":"样例解析结果"}`, "返回答案：样例解析结果", true},
		{`{"msg":"离线样例未收录"}`, "未返回可用答案", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tc.raw)) }))
		cfg := `{"setting":{"basicSetting":{"logOutFileSw":1},"apiQueSetting":{"protocol":"ocs","url":"` + srv.URL + `/?token=fixture_secret"}}}`
		if !mustOK(SaveConfigJSON(cfg)) {
			srv.Close()
			t.Fatal("save")
		}
		result := TestQuestionBankJSON()
		srv.Close()
		if mustOK(result) != tc.ok {
			t.Fatalf("unexpected probe result: %s", result)
		}
		for _, logs := range []string{GetRecentLogsJSON(100), GetRecentLogText()} {
			for _, want := range []string{"逐题日志 v2", "[题库测试] 答题来源：外部题库", "｜题干：", tc.want} {
				if !strings.Contains(logs, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(logs, "fixture_secret") {
				t.Fatal("credential in logs")
			}
		}
	}
}
