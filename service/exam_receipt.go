package service

import (
	"encoding/json"
	"strings"
)

func hasExamAnswer(values []string) bool {
	for _, s := range values {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

type examReceipt struct {
	accepted, rejected, final   bool
	questionID, answer, message string
}

func (r examReceipt) answered(id string) bool {
	return r.accepted && id != "" && r.questionID == id && strings.TrimSpace(r.answer) != ""
}

func readExamReceipt(raw string) examReceipt {
	var body struct {
		Status         any      `json:"status"`
		Message        string   `json:"msg"`
		ConsumeMinutes *float64 `json:"consumeMinutes"`
		Monitor        struct {
			ID     any    `json:"questionId"`
			Answer string `json:"answer"`
		} `json:"monitorparam"`
	}
	r := examReceipt{message: "无法识别平台回执"}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&body) != nil {
		return r
	}
	if body.Message != "" {
		r.message = body.Message
	}
	switch body.Status {
	case true, "true", "success":
		r.accepted = true
	case false, "false", "error", "fail", "failed":
		r.rejected = true
	}
	switch id := body.Monitor.ID.(type) {
	case string:
		r.questionID = id
	case json.Number:
		r.questionID = id.String()
	}
	r.answer = body.Monitor.Answer
	r.final = r.accepted && body.ConsumeMinutes != nil
	return r
}
