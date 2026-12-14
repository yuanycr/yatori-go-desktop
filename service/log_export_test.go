package service

import (
	"fmt"
	"strings"
	"testing"
)

func TestLogExportSnapshot(t *testing.T) {
	h := NewLogHub()
	defer h.Close()
	if s := h.RecentLogText(); s != "" {
		t.Fatal("unexpected empty-state data")
	}
	dir := t.TempDir()
	if err := h.ConfigureFiles(dir, true, false); err != nil {
		t.Fatal(err)
	}
	first := h.Push("中文开始")
	for i := 0; i < logBufSize; i++ {
		h.Push(fmt.Sprintf("进度 %d", i))
	}
	last := h.Push("结束 token=private-sample")
	s := h.RecentLogText()
	if !strings.HasPrefix(s, first+"\n") || !strings.HasSuffix(s, last+"\n") || strings.Contains(s, "private-sample") {
		t.Fatal("incomplete or unsanitized file export")
	}
	if err := h.ConfigureFiles(dir, false, false); err != nil {
		t.Fatal(err)
	}
	newest := h.Push("只在内存")
	if s2 := h.RecentLogText(); strings.Contains(s2, first) || !strings.HasSuffix(s2, newest+"\n") {
		t.Fatal("stale file used instead of memory")
	}
}

func TestUserFacingReceiptLogs(t *testing.T) {
	for raw, want := range map[string]string{
		`{"msg":"success！","answerId":12,"status":true}`: "平台已确认保存",
		`{"status":false}`: "保存未确认", "": "保存未确认", "<html>": "已收到响应，保存状态未知",
	} {
		if got := workReceiptLog(raw); got != want {
			t.Fatalf("%q: got %q", raw, got)
		}
	}
	got := formatXXTLog("学习通", "测试", "课程", "", "作业", "消息")
	if !strings.HasSuffix(got, "【课程】【作业】消息") {
		t.Fatal(got)
	}
}
