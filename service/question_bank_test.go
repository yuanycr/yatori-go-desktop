package service

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestQBankProbeShowsRequestedQuestionAndActualAnswer(t *testing.T) {
	stems := make(map[string]bool)
	for _, p := range questionBankProbes {
		if p.stem == "" || stems[p.stem] || len(p.options) != 4 {
			t.Fatalf("invalid probe: %+v", p)
		}
		stems[p.stem] = true
	}
	if len(stems) != 5 {
		t.Fatalf("want five different questions, got %d", len(stems))
	}
	for _, raw := range []string{`{"answer":"接口原样返回"}`, `{"data":{"questions":[{"answer":"接口原样返回"}]}}`, `{"msg":"未收录"}`} {
		var stem string
		var requests int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			stem = r.URL.Query().Get("title")
			_, _ = w.Write([]byte(raw))
		}))
		msg, err := TestQuestionBank(ApiQueSetting{Url: server.URL, Protocol: "ocs", Method: "GET"})
		server.Close()
		if !stems[stem] || requests != 1 {
			t.Fatalf("stem=%q requests=%d", stem, requests)
		}
		if strings.Contains(raw, "未收录") {
			if err == nil || !strings.Contains(err.Error(), stem) || !strings.Contains(err.Error(), "未收录") {
				t.Fatalf("missing query context: %v", err)
			}
			continue
		}
		if err != nil || !strings.Contains(msg, "测试题「"+stem+"」，解析答案：接口原样返回") {
			t.Fatalf("result=%q err=%v", msg, err)
		}
	}
}

func TestQBankMultiDelimiterMatchesOptions(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want []string
	}{
		{"甲#乙", []string{"甲", "乙"}},
		{"甲#!#乙", []string{"甲", "乙"}},
		{"甲###乙", []string{"甲", "乙"}},
		{"科目#1", []string{"科目#1"}},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"answer":"` + c.raw + `"}`))
		}))
		res, err := QueryQuestionBank(ApiQueSetting{Url: server.URL, Protocol: "ocs", AnswerSplit: "#!#"},
			QuestionBankQuestion{Type: "多选题", Content: "测试", Options: []string{"甲", "乙", "科目#1"}})
		server.Close()
		if err != nil || !reflect.DeepEqual(res.Answers, c.want) {
			t.Fatalf("raw=%q result=%v err=%v", c.raw, res.Answers, err)
		}
	}
}

func TestExtractAnswersWanjuan(t *testing.T) {
	raw := `{"code":1,"data":{"questions":[{"answer":"A#C"}]}}`
	got := extractAnswersFromJSON(raw, "data.questions.0.answer", "#")
	want := []string{"A", "C"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("answers=%v want %v", got, want)
	}
}

func TestExtractAnswersZError(t *testing.T) {
	raw := `{"code":1,"data":{"data":"正确"}}`
	got := extractAnswersFromJSON(raw, "data.data", "#")
	want := []string{"正确"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("answers=%v want %v", got, want)
	}
}

func TestExtractAnswersCustomArray(t *testing.T) {
	raw := `{"answers":["A","B","A",""]}`
	got := extractAnswersFromJSON(raw, "answers", "#")
	want := []string{"A", "B"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("answers=%v want %v", got, want)
	}
}

func TestWanjuanQuestionType(t *testing.T) {
	cases := map[string]string{
		"单选题": "single",
		"多选题": "multiple",
		"判断题": "judge",
		"填空题": "completion",
		"简答题": "short",
	}
	for in, want := range cases {
		if got := wanjuanQuestionType(in); got != want {
			t.Fatalf("%s => %s want %s", in, got, want)
		}
	}
}

func TestBuildQuestionBankPayloadXHWL(t *testing.T) {
	setting := normalizeQuestionBankSetting(ApiQueSetting{Protocol: "xhwlgzs"})
	payload := buildQuestionBankPayload(setting, QuestionBankQuestion{
		Type:       "single choice",
		Content:    "1+1?",
		OptionsMap: map[string]string{"A": "1", "B": "2"},
	})
	if payload["value"] != "1+1?" {
		t.Fatalf("value=%v", payload["value"])
	}
	if payload["type"] != 0 {
		t.Fatalf("type=%v want 0", payload["type"])
	}
	options, ok := payload["options"].(map[string]string)
	if !ok || options["B"] != "2" {
		t.Fatalf("options=%#v", payload["options"])
	}
}

func TestApplyBearerAuth(t *testing.T) {
	setting := normalizeQuestionBankSetting(ApiQueSetting{Protocol: "xhwlgzs", Token: "abc"})
	payload := map[string]any{}
	endpoint := setting.Url
	headers := map[string]string{}
	applyAuth(setting, payload, &endpoint, headers)
	if headers["Authorization"] != "Bearer abc" {
		t.Fatalf("headers=%v", headers)
	}
	if _, ok := payload["Authorization"]; ok {
		t.Fatalf("bearer token should not be written to body: %v", payload)
	}
}

func TestNormalizeQuestionBankInfersXHWLFromURL(t *testing.T) {
	setting := normalizeQuestionBankSetting(ApiQueSetting{
		Url:           "https://api.tiku.xhwlgzs.cn/v1/questions/search",
		Protocol:      "yatori",
		AuthType:      "none",
		TokenParam:    "token",
		QuestionField: "content",
		AnswerPath:    "question.answers",
	})
	if setting.Protocol != "xhwlgzs" {
		t.Fatalf("protocol=%q want xhwlgzs", setting.Protocol)
	}
	if setting.AuthType != "bearer" {
		t.Fatalf("authType=%q want bearer", setting.AuthType)
	}
	if setting.TokenParam != "Authorization" {
		t.Fatalf("tokenParam=%q want Authorization", setting.TokenParam)
	}
	if setting.QuestionField != "value" {
		t.Fatalf("questionField=%q want value", setting.QuestionField)
	}
	if setting.AnswerPath != "data.answer" {
		t.Fatalf("answerPath=%q want data.answer", setting.AnswerPath)
	}
}

func TestNormalizeQuestionBankRewritesXHWLGenerateURL(t *testing.T) {
	setting := normalizeQuestionBankSetting(ApiQueSetting{
		Url:      "https://api.tiku.xhwlgzs.cn/v1/questions/generate",
		Protocol: "yatori",
	})
	if setting.Url != "https://api.tiku.xhwlgzs.cn/v1/questions/search" {
		t.Fatalf("url=%q want search endpoint", setting.Url)
	}
}
