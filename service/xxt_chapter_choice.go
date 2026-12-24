package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	xxt "github.com/yatori-dev/yatori-go-core/api/xuexitong"
	"github.com/yatori-dev/yatori-go-core/que-core/qtype"
	"github.com/yatori-dev/yatori-go-core/utils/qutils"
)

var chapterLabel = regexp.MustCompile("^[（(]?([A-Na-n])[）).．、:：][[:space:]]*(.+)$")

// 题库有时把选项中的标点也当作分隔符。保留分界，避免 3、18 和 318 混淆。
func chapterOptionKey(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '，', ',', '、', '；', ';', '|', '\n':
			return '、'
		}
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

// 匹配完整选项，不让 Core 对每个短语分别做相似度匹配。
func chapterChoiceValues(q xxt.ChoiceQue, parts []string) []string {
	if len(parts) == 0 || len(parts) > 128 {
		return nil
	}
	keys := make(map[string]string)
	for _, v := range q.Options {
		k := chapterOptionKey(v)
		if k == "" {
			continue
		}
		if _, exists := keys[k]; exists {
			keys[k] = ""
		} else {
			keys[k] = v
		}
	}
	match := func(s string, labeled bool) string {
		if text, ok := keys[s]; ok {
			return text
		}
		if labeled {
			// 选项顺序可能变化，带字母的答案仍按完整文本定位。
			if m := chapterLabel.FindStringSubmatch(s); m != nil {
				return keys[m[2]]
			}
		}
		return ""
	}
	var out []string
	appendOne := func(v string) bool {
		if v == "" || keys[chapterOptionKey(v)] != v {
			return false
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
		return q.Type == qtype.MultipleChoice || len(out) == 1
	}
	for i := 0; i < len(parts); {
		// 只有原始片段自带的标号才是前缀，不能把 ["A", "南"] 拼成 "A、南" 后丢掉 A。
		first := chapterOptionKey(parts[i])
		labeled := chapterLabel.MatchString(first)
		end := i
		text := ""
		joined := ""
		for j := i; j < len(parts); j++ {
			if j != i {
				joined += "、"
			}
			joined += chapterOptionKey(parts[j])
			if v := match(joined, labeled); v != "" {
				text, end = v, j+1
			}
		}
		if end > i {
			if !appendOne(text) {
				return nil
			}
			i = end
			continue
		}
		// 只接受明确的选项字母；不猜测未匹配的自由文本。
		for _, letters := range strings.Split(strings.ToUpper(first), "、") {
			if letters == "" {
				return nil
			}
			for _, ch := range letters {
				if ch < 'A' || ch > 'N' || !appendOne(q.Options[string(ch)]) {
					return nil
				}
			}
		}
		i++
	}
	return out
}

func chapterQuestionIDs(qa xxt.Question) map[string]string {
	ids := make(map[string]string)
	add := func(kind, id string) {
		if _, dup := ids[id]; dup {
			ids[id] = ""
		} else {
			ids[id] = kind
		}
	}
	for _, q := range qa.Choice {
		add(q.Type.String(), q.Qid)
	}
	for _, q := range qa.Judge {
		add("judge", q.Qid)
	}
	for _, q := range qa.Fill {
		add("fill", q.Qid)
	}
	for _, q := range qa.Short {
		add("short", q.Qid)
	}
	for _, q := range qa.TermExplanation {
		add("term", q.Qid)
	}
	for _, q := range qa.Essay {
		add("essay", q.Qid)
	}
	for _, q := range qa.Matching {
		add("matching", q.Qid)
	}
	for _, q := range qa.Other {
		add("other", q.Qid)
	}
	return ids
}

func chapterLayoutError(qa xxt.Question) error {
	ids := chapterQuestionIDs(qa)
	if len(ids) == 0 {
		return fmt.Errorf("未解析出题目")
	}
	for id, kind := range ids {
		if id == "" || strings.TrimSpace(id) != id || strings.HasPrefix(id, "question_") {
			return fmt.Errorf("缺少真实题号，可能是只读页面或题目格式不兼容")
		}
		if kind == "" {
			return fmt.Errorf("题号重复或题型异常")
		}
	}
	for i, q := range qa.Choice {
		if q.Type != qtype.SingleChoice && q.Type != qtype.MultipleChoice {
			return fmt.Errorf("第 %d 道选择题题型不受支持", i+1)
		}
		if len(q.Options) < 2 || len(q.Options) > 14 {
			return fmt.Errorf("第 %d 道选择题选项不完整", i+1)
		}
		for j := range len(q.Options) {
			if strings.TrimSpace(q.Options[string(rune('A'+j))]) == "" {
				return fmt.Errorf("第 %d 道选择题选项缺失", i+1)
			}
		}
	}
	return nil
}

// 校验 Core 实际拼接的选项字母，包括刷新后选项顺序发生变化的情况。
func chapterChoiceLetters(q xxt.ChoiceQue) (string, error) {
	var opts []string
	for i := range len(q.Options) {
		opts = append(opts, q.Options[string(rune('A'+i))])
	}
	if q.Type == qtype.SingleChoice && len(q.Answers) > 1 {
		return "", fmt.Errorf("单选题有多个答案")
	}
	var letters []string
	for _, answer := range q.Answers {
		if answer == "" || !slices.Contains(opts, answer) {
			return "", fmt.Errorf("答案与选项不一致")
		}
		letter := qutils.SimilarityArraySelect(answer, opts)
		if q.Options[letter] != answer || slices.Contains(letters, letter) {
			return "", fmt.Errorf("选项映射异常或重复")
		}
		letters = append(letters, letter)
	}
	slices.Sort(letters)
	return strings.Join(letters, ""), nil
}

func validateChapterChoices(qa xxt.Question) error {
	for i, q := range qa.Choice {
		if _, err := chapterChoiceLetters(q); err != nil {
			return fmt.Errorf("第 %d 道选择题：%w", i+1, err)
		}
	}
	return nil
}

func restoreChapterAnswers(fresh *xxt.Question, previous xxt.Question) error {
	if err := chapterLayoutError(*fresh); err != nil {
		return err
	}
	if !maps.Equal(chapterQuestionIDs(*fresh), chapterQuestionIDs(previous)) {
		return fmt.Errorf("刷新后题号或题型变化")
	}
	old := make(map[string]xxt.ChoiceQue, len(previous.Choice))
	for _, q := range previous.Choice {
		old[q.Qid] = q
	}
	for _, q := range fresh.Choice {
		prev := old[q.Qid]
		if strings.TrimSpace(q.Text) != strings.TrimSpace(prev.Text) ||
			!slices.Equal(slices.Sorted(maps.Values(q.Options)), slices.Sorted(maps.Values(prev.Options))) {
			return fmt.Errorf("刷新后选择题题干或选项内容变化")
		}
	}
	copyChapterQuestionAnswers(fresh, &previous)
	return validateChapterChoices(*fresh)
}

func chapterReceipt(raw string, submit bool) string {
	info := receiptForLog(raw)
	var v struct {
		Status    *bool           `json:"status"`
		Msg       string          `json:"msg"`
		Message   string          `json:"message"`
		StuStatus json.RawMessage `json:"stuStatus"`
	}
	if json.Unmarshal([]byte(raw), &v) != nil || v.Status == nil {
		return "章节测验结果未确认，服务器返回：" + info
	}
	if !*v.Status || xxtSubmitResponseFailed(raw) {
		return "章节测验保存/提交失败，服务器返回：" + info
	}
	msg := strings.TrimSpace(v.Msg + " " + v.Message)
	if !submit || strings.Contains(msg, "保存成功") || strings.Contains(msg, "暂存") {
		return "章节测验仅保存，未提交，服务器返回：" + info
	}
	state := strings.Trim(string(v.StuStatus), `"`)
	// 日志中已交卷的通用 success! 回执同时包含 stuStatus；空回执不推断成功。
	if strings.HasPrefix(msg, "提交成功") || strings.HasPrefix(msg, "作业提交成功") ||
		(strings.EqualFold(strings.TrimRight(msg, "!！"), "success") && (state == "3" || state == "4" || state == "5")) {
		return "章节测验提交成功，服务器返回：" + info
	}
	return "章节测验结果未确认，服务器返回：" + info
}
