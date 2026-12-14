package service

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/html"
	consoleConfig "yatori-go-console/config"
)

var answerLogURL = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)

func logHost(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "未提供域名"
}

func questionBankAnswerLog(bank ApiQueSetting, q QuestionBankQuestion, answers []string, err error) string {
	stem := cleanAnswerText(q.Content)
	if stem == "" {
		stem = "（无题干文本）"
	}
	label := fmt.Sprintf("答题来源：外部题库（%s，%s）｜题干：%s｜", receiptText(bank.Protocol), logHost(bank.Url), stem)
	if err != nil {
		return label + "未返回可用答案：" + cleanAnswerText(err.Error())
	}
	return label + "返回答案：" + logAnswerValues(answers)
}

func cleanAnswerText(raw string) string {
	z := html.NewTokenizer(strings.NewReader(raw))
	var b strings.Builder
	for {
		switch z.Next() {
		case html.ErrorToken:
			return receiptText(answerLogURL.ReplaceAllStringFunc(b.String(), logHost))
		case html.TextToken:
			b.Write(z.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, _ := z.TagName()
			switch string(tag) {
			case "img":
				b.WriteString("〔图片〕")
			case "br", "p", "div":
				b.WriteByte(' ')
			case "script", "style":
				z.Next()
			}
		}
	}
}

func logAnswerValues(values []string) string {
	var parts []string
	for _, v := range values {
		if s := cleanAnswerText(v); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "（无）"
	}
	return receiptText(strings.Join(parts, " ｜ "))
}

func logMappedAnswers(values map[string][]string) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var answers []string
	for _, k := range keys {
		answers = append(answers, values[k]...)
	}
	return logAnswerValues(answers)
}

func answerQuestionHeader(n int, kind, stem string, mode int, cfg consoleConfig.Setting) string {
	source := "未启用答题来源"
	switch mode {
	case 1:
		source = "外部 AI（" + receiptText(fmt.Sprint(cfg.AiSetting.AiType)+" / "+cfg.AiSetting.Model) + "）"
	case 2:
		source = "外部题库"
	case 3:
		source = "学习通内置 AI"
	}
	if stem = cleanAnswerText(stem); stem == "" {
		stem = "（无题干文本）"
	}
	return fmt.Sprintf("第 %d 题｜答题来源：%s｜题型：%s｜题干：%s", n, source, receiptText(kind), stem)
}
