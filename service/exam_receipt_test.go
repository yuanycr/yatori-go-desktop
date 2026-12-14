package service

import "testing"

func TestExamReceiptEvidence(t *testing.T) {
	for _, tc := range []struct {
		raw                            string
		ack, answered, rejected, final bool
	}{
		{`{"status":"success","msg":"提交成功","monitorparam":{"questionId":"42","answer":""}}`, true, false, false, false},
		{`{"status":"success","monitorparam":{"questionId":42,"answer":"B"}}`, true, true, false, false},
		{`{"status":"success","monitorparam":{"questionId":"41","answer":"B"}}`, true, false, false, false},
		{`{"status":"error","msg":"限时提交：考试1分钟内不允许提交考试"}`, false, false, true, false},
		{`{"status":"success","consumeMinutes":5}`, true, false, false, true},
		{`{}`, false, false, false, false},
		{"not json", false, false, false, false},
	} {
		r := readExamReceipt(tc.raw)
		if r.accepted != tc.ack || r.answered("42") != tc.answered || r.rejected != tc.rejected || r.final != tc.final {
			t.Errorf("%s -> %+v", tc.raw, r)
		}
	}
	if hasExamAnswer(nil) || hasExamAnswer([]string{"", " "}) || !hasExamAnswer([]string{"false"}) {
		t.Fatal("blank answer check")
	}
}
