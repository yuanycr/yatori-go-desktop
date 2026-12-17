package service

import (
	"context"
	"errors"
	"testing"

	xuexitongApi "github.com/yatori-dev/yatori-go-core/api/xuexitong"

	consoleConfig "yatori-go-console/config"
)

func TestXXTCourseStages(t *testing.T) {
	on, off := 1, 0
	for _, tc := range []struct {
		name                string
		video, auto         int
		chapter, work, exam *int
		want                string
	}{
		{"只做作业", 0, 1, &off, &on, nil, "答题"},
		{"只做考试", 0, 2, &off, nil, &on, "答题"},
		{"作业和考试仅调度一次", 0, 2, &off, &on, &on, "答题"},
		{"章测默认开启", 0, 1, nil, &on, nil, "答题章节"},
		{"只做章测", 0, 2, &on, nil, nil, "章节"},
		{"关闭自动答题", 0, 0, &on, &on, &on, ""},
		{"全部关闭", 0, 1, &off, &off, &off, ""},
		{"串行视频", 1, 0, nil, nil, nil, "章节"},
		{"并发课程", 2, 1, &off, &on, nil, "章节答题"},
		{"并发任务点", 3, 2, &on, &on, &on, "章节答题"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cc := consoleConfig.CoursesCustom{VideoModel: tc.video, AutoExam: tc.auto,
				CxChapterTestSw: tc.chapter, CxWorkSw: tc.work, CxExamSw: tc.exam}
			got := ""
			runXXTCourseStages(context.Background(), cc, func() { got += "章节" }, func() { got += "答题" })
			if got != tc.want {
				t.Fatalf("执行顺序 %q，期望 %q", got, tc.want)
			}
		})
	}
}

func TestXXTCourseCancellationBetweenStages(t *testing.T) {
	on := 1
	for _, video := range []int{0, 1} {
		ctx, cancel := context.WithCancel(context.Background())
		cc := consoleConfig.CoursesCustom{VideoModel: video, AutoExam: 1, CxWorkSw: &on}
		calls := 0
		stop := func() { calls++; cancel() }
		runXXTCourseStages(ctx, cc, stop, stop)
		runXXTCourseStages(ctx, cc, stop, stop)
		cancel()
		if calls != 1 {
			t.Errorf("videoModel=%d 取消后执行次数异常：%d", video, calls)
		}
	}
}

func TestXXTCourseNameSet(t *testing.T) {
	const course = "示例学年第二学期 示例课程乙(总第1期)"
	include := xxtCourseNameSet([]string{"示例课程甲", course, "示例课程丙"})
	for _, name := range []string{
		"示例课程甲",
		"示例学年第二学期\u00a0示例课程乙(总第1期)",
		"示例课程丙",
	} {
		if !include[xxtCourseNameKey(name)] {
			t.Errorf("漏选课程 %q", name)
		}
	}
	exclude := xxtCourseNameSet([]string{" 示例学年第二学期\u3000 \t示例课程乙(总第1期)  "})
	if !exclude[xxtCourseNameKey(course)] {
		t.Error("排除列表中的全角和连续空白未匹配")
	}
	for _, name := range []string{
		"示例学年第一学期 示例课程乙(总第1期)",
		"示例学年第二学期 示例课程乙(总第2期)",
		"示例学年第二学期示例课程乙(总第1期)",
		"示例课程乙",
	} {
		if include[xxtCourseNameKey(name)] {
			t.Errorf("误选课程 %q", name)
		}
	}
}

func TestXXTExtractExamJumpURL(t *testing.T) {
	html := `<input type="hidden" id="examJumpUrl" value="/exam-ans/exam/phone/task-exam?courseId=1&amp;code=t8918554" />`
	got := xxtExtractExamJumpURL(html)
	want := `/exam-ans/exam/phone/task-exam?courseId=1&code=t8918554`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestXXTExtractExamCodeDoesNotTreatTypeAsCode(t *testing.T) {
	raw := `https://mooc1-api.chaoxing.com/exam-ans/android/mtaskmsgspecial?taskrefId=10808239&type=exam&code=`
	if got, src := xxtExtractExamCode(raw); got != "" || src != "" {
		t.Fatalf("unexpected code %q src %q", got, src)
	}
}

func TestXXTExtractExamCodeFromExplicitCode(t *testing.T) {
	raw := `window.examConfig = { examCode: "t8918554" }`
	got, src := xxtExtractExamCode(raw)
	if got != "t8918554" || src == "" {
		t.Fatalf("got %q src %q", got, src)
	}
}

func TestXXTExtractExamQuestionTotal(t *testing.T) {
	cases := []struct {
		html string
		want int
	}{
		{`<div aria-label='当前第1 题; 共6题'><span>1/6</span></div>`, 6},
		{`<h3>单选题（共6题，30.0分）</h3>`, 6},
		{`<span>1/12</span>`, 12},
	}
	for _, tc := range cases {
		if got := xxtExtractExamQuestionTotal(tc.html); got != tc.want {
			t.Fatalf("got %d want %d for %q", got, tc.want, tc.html)
		}
	}
}

func TestXXTSubmitResponseFailed(t *testing.T) {
	failed := []string{
		`{"status":false,"msg":"enc error!"}`,
		`{"success":false}`,
		`提交失败，请重试`,
		`enc error`,
		``,
	}
	for _, raw := range failed {
		if !xxtSubmitResponseFailed(raw) {
			t.Errorf("expected failed response: %q", raw)
		}
	}
	passed := []string{`{"status":true}`, `{"success":true,"msg":"ok"}`, `ok`}
	for _, raw := range passed {
		if xxtSubmitResponseFailed(raw) {
			t.Errorf("expected successful response: %q", raw)
		}
	}
}

func TestXXTCaptchaErrorDoesNotLookLikeExamCode(t *testing.T) {
	if !isXXTCaptchaError(errors.New("考试滑块验证码处理失败")) {
		t.Fatal("slider failure was not classified as captcha")
	}
	if isXXTCaptchaError(errors.New("考试码错误")) {
		t.Fatal("exam code error was classified as captcha")
	}
}

func TestCopyChapterQuestionAnswersKeepsFreshMetadata(t *testing.T) {
	src := xuexitongApi.Question{
		JobId:  "old-job",
		Choice: []xuexitongApi.ChoiceQue{{Qid: "c1", Answers: []string{"A"}}},
		Fill:   []xuexitongApi.FillQue{{Qid: "f1", OpFromAnswer: []string{"hello"}}},
	}
	dst := xuexitongApi.Question{
		JobId:  "fresh-job",
		Choice: []xuexitongApi.ChoiceQue{{Qid: "c1"}},
		Fill:   []xuexitongApi.FillQue{{Qid: "f1"}},
	}
	copyChapterQuestionAnswers(&dst, &src)
	if dst.JobId != "fresh-job" || len(dst.Choice[0].Answers) != 1 || dst.Choice[0].Answers[0] != "A" {
		t.Fatalf("fresh metadata or choice answer was lost: %+v", dst)
	}
	if got := dst.Fill[0].OpFromAnswer; len(got) != 1 || got[0] != "hello" {
		t.Fatalf("fill answer was not copied: %+v", dst.Fill[0].OpFromAnswer)
	}
	src.Choice[0].Answers[0] = "B"
	if dst.Choice[0].Answers[0] != "A" {
		t.Fatal("answer copy aliases source slice")
	}
}
