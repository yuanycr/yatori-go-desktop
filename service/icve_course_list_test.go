package service

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestICVECourseEnvelope(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		count int
		bad   bool
	}{
		{`{"code":200,"rows":[]}`, 0, false},
		{`{"code":"200","rows":[],"data":{"records":[{"courseId":9007199254740993,"courseInfoId":21,"status":1,"courseName":"示例"}]}}`, 1, false},
		{`{"code":401,"rows":[]}`, 0, true},
		{`{"code":200,"data":{"unknown":[]}}`, 0, true},
		{`<html>login</html>`, 0, true},
		{`{"rows":[{"courseId":"c","courseInfoId":"i","name":"有效"},{"courseName":"缺少标识"}]}`, 1, true},
	} {
		got, err := decodeICVECourses(tc.raw)
		if len(got) != tc.count || (err != nil) != tc.bad {
			t.Fatalf("got=%v err=%v", got, err)
		}
		if strings.Contains(tc.raw, "9007199254740993") && got[0].CourseId != "9007199254740993" {
			t.Fatal("ID precision lost")
		}
	}
}

func TestResourceCoursePaging(t *testing.T) {
	first := `{"total":"2","rows":[{"courseId":"a","courseInfoId":"i","name":"甲"}]}`
	second := `{"total":2,"rows":[{"courseId":"b","courseInfoId":"j","name":"乙"}]}`
	for _, tc := range []struct {
		next string
		bad  bool
	}{{second, false}, {first, true}, {`{"total":2,"rows":[]}`, true}, {`{"code":403}`, true}} {
		calls := 0
		rows, err := readResourceCoursePages("https://example.invalid/list?pageSize=100&flag=1", func(s string) (string, error) {
			calls++
			u, _ := url.Parse(s)
			if u.Query().Get("flag") != "1" {
				t.Fatal("lost filter")
			}
			switch u.Query().Get("pageNum") {
			case "1":
				return first, nil
			case "2":
				return tc.next, nil
			default:
				t.Fatal("unexpected page")
				return "", nil
			}
		})
		if calls != 2 || (err != nil) != tc.bad || !tc.bad && len(rows) != 2 {
			t.Fatalf("calls=%d rows=%d err=%v", calls, len(rows), err)
		}
	}
}

func TestResourceStudyReceipt(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{{`{"code":200}`, true}, {`{"code":"200"}`, true}, {`{"code":200,"success":false}`, false}, {`{"code":401}`, false}, {`{"code":500}`, false}, {`{}`, false}, {"<html>login</html>", false}, {"", false}} {
		if (validateICVEStudyReceipt(tc.body) == nil) != tc.ok {
			t.Errorf("unexpected receipt result for %q", tc.body)
		}
	}
}

func TestICVECourseCollection(t *testing.T) {
	full := `{"rows":[{"courseId":"c","courseInfoId":"i","courseName":"示例"}]}`
	for _, tc := range []struct {
		first, rest string
		count       int
		bad         bool
	}{
		{"", full, 1, false}, {full, full, 1, false}, {"", `{"rows":[]}`, 0, true},
		{`{"rows":[]}`, `{"rows":[]}`, 0, false}, {`{"code":403}`, `{"code":403}`, 0, true},
	} {
		n := 0
		got, err := collectICVEStudentCourses(func(_ string) (string, error) {
			n++
			if n == 1 {
				if tc.first == "" {
					return "", errors.New("timeout")
				}
				return tc.first, nil
			}
			return tc.rest, nil
		})
		if len(got) != tc.count || (err != nil) != tc.bad {
			t.Fatalf("got=%v err=%v", got, err)
		}
	}
}
