package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	consoleConfig "yatori-go-console/config"
)

func TestAnswerLogContext(t *testing.T) {
	var cfg consoleConfig.Setting
	cfg.AiSetting.Model = "example-model"
	for mode, source := range map[int]string{1: "example-model", 2: "外部题库", 3: "学习通内置 AI"} {
		line := answerQuestionHeader(3, "多选题", `<p>选择 A &amp; B</p><img src="https://test.invalid/?token=private">`, mode, cfg)
		for _, want := range []string{"第 3 题", source, "多选题", "选择 A & B", "〔图片〕"} {
			if !strings.Contains(line, want) {
				t.Fatal(line)
			}
		}
		if strings.Contains(line, "private") {
			t.Fatal("image URL leaked")
		}
	}
	if logAnswerValues([]string{"A", "C"}) != "A ｜ C" || logAnswerValues(nil) != "（无）" {
		t.Fatal("bad answer list")
	}
}

func TestRuntimeQuestionBankLog(t *testing.T) {
	old := GetRuntimeQuestionBankSetting("")
	t.Cleanup(func() { SetRuntimeQuestionBankSetting(old) })
	for _, tc := range []struct {
		raw, want string
		count     int
	}{
		{`{"answer":"甲#!#乙"}`, "返回答案：甲 ｜ 乙", 2},
		{`{"msg":"IP 绑定数量已达上限"}`, "IP 绑定数量已达上限", 0},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tc.raw)) }))
		SetRuntimeQuestionBankSetting(ApiQueSetting{Url: srv.URL + "/?token=private", Protocol: "ocs", AnswerSplit: "#!#"})
		var line string
		a := queryExternalQuestion(consoleConfig.Setting{}, QuestionBankQuestion{Type: "多选题", Content: "测试", Options: []string{"甲", "乙"}}, func(s string) { line = s })
		srv.Close()
		if len(a) != tc.count || !strings.Contains(line, tc.want) || !strings.Contains(line, "127.0.0.1") || strings.Contains(line, "private") {
			t.Fatalf("answers=%v line=%q", a, line)
		}
	}
}
