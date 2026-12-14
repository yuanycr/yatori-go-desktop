package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReceiptForLog(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{"msg":"success！","answerId":9007199254740993,"stuStatus":5,"status":true}`, `{"answerId":9007199254740993,"msg":"success！","status":true,"stuStatus":5}`},
		{`{"status":false,"msg":"保存失败：作业已过期"}`, `{"msg":"保存失败：作业已过期","status":false}`},
		{`{"status":"success","monitorparam":{"answer":"B","questionId":"42","cookie":"private"}}`, `{"monitorparam":{"answer":"B","questionId":"42"},"status":"success"}`},
		{`{"error":{"cookie":"private"},"token":"private","msg":"token=private"}`, `{"msg":"token=[REDACTED]"}`},
		{"  ", "（空响应）"}, {"保存失败\r\n请稍后", "保存失败 请稍后"},
	} {
		if got := receiptForLog(tc.raw); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	for _, s := range []string{"<html>private", "{broken private", `{"cookie":"private"}`} {
		if strings.Contains(receiptForLog(s), "private") {
			t.Error("unsafe fallback")
		}
	}
	got := receiptForLog(`{"msg":"` + strings.Repeat("测", 500) + `"}`)
	if !json.Valid([]byte(got)) || !strings.Contains(got, "已截断") {
		t.Error("long message not safely truncated")
	}
}
