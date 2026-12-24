package service

import (
	"slices"
	"strings"
	"testing"

	xxt "github.com/yatori-dev/yatori-go-core/api/xuexitong"
	"github.com/yatori-dev/yatori-go-core/que-core/qtype"
)

func TestChapterChoiceCardinality(t *testing.T) {
	for _, tt := range []struct {
		name        string
		multi       bool
		parts, want []string
	}{
		{"parts of one complete option", false, []string{"A.左端", "中间", "右端"}, []string{"左端，中间，右端"}},
		{"numeric option", false, []string{"3", "18"}, []string{"3、18"}},
		{"one label and text", false, []string{"B. 右侧"}, []string{"右侧"}},
		{"same choice twice", false, []string{"右侧", "B"}, []string{"右侧"}},
		{"conflicting single", false, []string{"B", "C"}, nil},
		{"duplicate single text", false, []string{"右侧", "右侧", "右侧"}, []string{"右侧"}},
		{"not an option", false, []string{"没有可靠匹配"}, nil},
		{"duplicate multi answers", true, []string{"B", "右侧", "C"}, []string{"右侧", "3、18"}},
		{"multi valid letters", true, []string{"BC"}, []string{"右侧", "3、18"}},
		{"multi comma letters", true, []string{"B,C"}, []string{"右侧", "3、18"}},
		{"do not invent a prefix", true, []string{"B", "A", "右侧"}, []string{"右侧", "左端，中间，右端"}},
		{"reordered label", false, []string{"A.右侧"}, []string{"右侧"}},
		{"no punctuation collapse", false, []string{"318"}, nil},
		{"conflicting letter and text", false, []string{"C", "右侧"}, nil},
		{"punctuated multi option", true, []string{"左端", "中间", "右端", "右侧"}, []string{"左端，中间，右端", "右侧"}},
		{"incomplete multi", true, []string{"C", "不存在"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q := xxt.ChoiceQue{Type: qtype.SingleChoice, Options: map[string]string{"A": "左端，中间，右端", "B": "右侧", "C": "3、18", "D": "3、22"}}
			if tt.multi {
				q.Type = qtype.MultipleChoice
			}
			got := normalizeChoiceAnswers(q, tt.parts, func(string) {})
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %q; want %q", got, tt.want)
			}
		})
	}
}

func TestChapterChoiceAmbiguity(t *testing.T) {
	q := xxt.ChoiceQue{Type: qtype.SingleChoice, Options: map[string]string{"A": "有、无", "B": "有，无", "C": "未知"}}
	for _, parts := range [][]string{{"有", "无"}, {"A"}, {"有，无"}} {
		if got := chapterChoiceValues(q, parts); len(got) != 0 {
			t.Fatalf("ambiguous choice %q accepted as %q", parts, got)
		}
	}
	q.Type = qtype.MultipleChoice
	q.Options = map[string]string{"A": "东", "B": "西", "C": "南"}
	q.Answers = chapterChoiceValues(q, []string{"C", "A", "南"})
	if labels, err := chapterChoiceLetters(q); labels != "AC" || err != nil {
		t.Fatalf("multi form %q: %v", labels, err)
	}
}

func TestChapterLayoutAndRefresh(t *testing.T) {
	base := func() xxt.Question {
		return xxt.Question{
			Choice: []xxt.ChoiceQue{{Qid: "41", Type: qtype.SingleChoice, Text: "选择", Options: map[string]string{"A": "北", "B": "东"}}},
			Judge:  []xxt.JudgeQue{{Qid: "42"}},
		}
	}
	original := base()
	original.Choice[0].Answers = []string{"东"}
	original.Judge[0].Answers = []string{"正确"}
	fresh := base()
	fresh.Choice[0].Options = map[string]string{"A": "东", "B": "北"}
	if err := restoreChapterAnswers(&fresh, original); err != nil {
		t.Fatal(err)
	}
	if label, err := chapterChoiceLetters(fresh.Choice[0]); err != nil || label != "A" {
		t.Fatalf("reordered choice %q: %v", label, err)
	}
	if !slices.Equal(fresh.Judge[0].Answers, []string{"正确"}) {
		t.Fatal("lost judge answer")
	}
	for _, edit := range []func(*xxt.Question){
		func(q *xxt.Question) { q.Choice[0].Qid = "question_1" },
		func(q *xxt.Question) { q.Choice[0].Options = nil },
		func(q *xxt.Question) { q.Judge[0].Qid = "41" },
		func(q *xxt.Question) { q.Judge[0].Qid = "" },
		func(q *xxt.Question) { q.Judge[0].Qid = "43" },
		func(q *xxt.Question) { q.Choice[0].Type = qtype.MultipleChoice },
		func(q *xxt.Question) { q.Choice[0].Options["B"] = "南" },
		func(q *xxt.Question) { q.Choice[0].Options["A"] = "西" },
		func(q *xxt.Question) { q.Choice[0].Text = "新题干" },
		func(q *xxt.Question) { q.Fill = []xxt.FillQue{{Qid: "question_3"}} },
	} {
		q := base()
		edit(&q)
		if err := restoreChapterAnswers(&q, original); err == nil {
			t.Errorf("accepted changed or invalid sheet %+v", q)
		}
	}
}

func TestChapterReceiptDistinguishesSave(t *testing.T) {
	for _, tt := range []struct {
		raw    string
		submit bool
		word   string
	}{
		{`{"msg":"保存成功！","status":true}`, true, "仅保存"},
		{`{"message":"暂存成功","status":true}`, true, "仅保存"},
		{`{"msg":"提交成功！","status":true}`, true, "提交成功"},
		{`{"status":true}`, true, "未确认"},
		{`{"status":true,"msg":"未提交"}`, true, "未确认"},
		{`{"status":true,"msg":"未提交成功"}`, true, "未确认"},
		{`{"msg":"success!","status":true}`, false, "仅保存"},
		{`{"msg":"success!","status":true,"stuStatus":4,"url":"DO_NOT_LOG"}`, true, "提交成功"},
		{`{"msg":"无效的参数：code-2！","status":false}`, true, "失败"},
		{`<html>error</html>`, true, "未确认"},
		{`{}`, true, "未确认"},
	} {
		got := chapterReceipt(tt.raw, tt.submit)
		if !strings.Contains(got, tt.word) || strings.Contains(got, "DO_NOT_LOG") {
			t.Fatalf("%s: %s", tt.word, got)
		}
	}
}
