package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type spocRoundTrip func(*http.Request) (*http.Response, error)

func (fn spocRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestSPOCCourseList(t *testing.T) {
	row := `{"courseId":9007199254740993,"courseName":"课程","presidingTeacher":"老师"}`
	for _, tc := range []struct {
		name  string
		pages []string
		count int
		err   bool
	}{
		{"five", []string{`{"code":200,"total":5,"rows":[` + strings.Repeat(row+",", 4) + row + `]}`}, 5, false},
		{"paged", []string{`{"total":10,"rows":[` + strings.Repeat(row+",", 8) + row + `]}`, `{"total":10,"rows":[` + row + `]}`}, 10, false},
		{"auth", []string{`{"code":401}`}, 0, true}, {"empty", []string{`{"rows":[],"total":0}`}, 0, false}, {"missing", []string{`{"code":200}`}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			client := &http.Client{Transport: spocRoundTrip(func(r *http.Request) (*http.Response, error) {
				if i >= len(tc.pages) {
					t.Fatal("excess request")
				}
				if r.URL.Host != spocHost || r.Method != "GET" || r.URL.Path != "/prod-api/spoc/courseInfoStudent/myCourseListNew" || r.URL.Query().Get("pageNum") != fmt.Sprint(i+1) || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Fatal("incorrect list request")
				}
				body := tc.pages[i]
				i++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			got, err := fetchSPOCCourses(context.Background(), client, "fixture")
			if (err != nil) != tc.err || len(got) != tc.count || i != len(tc.pages) {
				t.Fatalf("rows=%d calls=%d error=%v", len(got), i, err)
			}
			if len(got) > 0 && (got[0].CourseID != "9007199254740993" || got[0].CourseTeacher != "老师" || got[0].CourseName != "课程") {
				t.Fatal("incomplete course fields")
			}
		})
	}
}

func TestSPOCRouting(t *testing.T) {
	if !isSPOCPortal("https://zjy2.icve.com.cn/study/v2/course") {
		t.Fatal("portal not recognized")
	}
	for _, u := range []string{"", "https://zyk.icve.com.cn/", "https://zjy2.icve.com.cn.example.org", "https://zjy2.icve.com.cn@not.example"} {
		if isSPOCPortal(u) {
			t.Fatalf("wrong origin %s", u)
		}
	}
	if _, err := getSPOCCourses("token=other"); err == nil {
		t.Fatal("wrong session accepted")
	}
}

func TestSPOCOutline(t *testing.T) {
	for _, tc := range []struct {
		name, attribute, body string
		count                 int
		wantError             bool
	}{
		{"ordinary", "0", `[{"name":"第一章","parentId":0}]`, 1, false},
		{"textbook", "3", `{"code":200,"data":[{"name":"第一章","parentId":"0"},{"title":"子目录","parentId":"p"}]}`, 1, false},
		{"empty", "0", `[]`, 0, false}, {"missing", "0", `{"code":200}`, 0, true},
		{"auth", "0", `{"code":401}`, 0, true}, {"invalidTitle", "0", `[{}]`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: spocRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.Host != spocHost || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Fatal("unexpected request")
				}
				q := r.URL.Query()
				if q.Get("parentId") != "0" || q.Get("classId") != "c" || q.Get("courseInfoId") != "i" {
					t.Fatal("wrong course instance")
				}
				if tc.attribute == "3" {
					if r.URL.Path != "/prod-api/spoc/digital/design/student/directory" || q.Has("level") {
						t.Fatal("incorrect textbook query")
					}
				} else if r.URL.Path != "/prod-api/spoc/courseDesign/study/record" || q.Get("level") != "1" || q.Get("courseId") != "k" {
					t.Fatal("incorrect ordinary query")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			names, err := fetchSPOCOutline(context.Background(), client, "fixture", CourseVO{spocInfoID: "i", spocClassID: "c", CourseID: "k", spocAttribute: tc.attribute})
			if (err != nil) != tc.wantError || len(names) != tc.count || len(names) > 0 && names[0] != "第一章" {
				t.Fatalf("names=%v err=%v", names, err)
			}
			if tc.name == "auth" && !errors.Is(err, errSPOCAuth) {
				t.Fatal("lost auth failure")
			}
		})
	}
}

func TestSPOCProgress(t *testing.T) {
	rows := `{"rows":[{"courseName":"A","courseInfoId":70000000000000001,"classId":"c0"},{"courseName":"skip"},{"courseName":"B","courseInfoId":"i1","classId":"c1"},{"courseName":"C","classId":"c2"},{"courseName":"D","courseInfoId":"i3","classId":"c3"},{"courseName":"E","courseInfoId":"i4","classId":"c4"}]}`
	details := 0
	client := &http.Client{Transport: spocRoundTrip(func(r *http.Request) (*http.Response, error) {
		body, status := rows, 200
		if r.URL.String() != spocListURL+"?"+r.URL.RawQuery {
			if r.URL.Host != spocHost || r.URL.Path != "/prod-api/spoc/courseInfo/stuCourseInfo" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Fatal("unexpected detail request")
			}
			switch r.URL.Query().Get("classId") {
			case "c0":
				if r.URL.Query().Get("courseInfoId") != "70000000000000001" {
					t.Fatal("instance ID lost precision")
				}
				body = `{"code":200,"data":{"studySpeed":0}}`
			case "c1":
				body = `{"code":200,"data":{"studySpeed":"17.25"}}`
			case "c3":
				body = `{"code":200,"data":{}}`
			case "c4":
				status = 503
			default:
				t.Fatal("queried filtered course or missing instance")
			}
			details++
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	logged := 0
	got, err := collectSPOCProgress(context.Background(), client, "fixture", func(s string) string {
		if s == "skip" {
			return "excluded"
		}
		return ""
	}, func(CourseVO) { logged++ }, nil)
	if err != nil || len(got) != 5 || details != 4 || logged != 5 {
		t.Fatalf("rows=%d details=%d logged=%d err=%v", len(got), details, logged, err)
	}
	if !got[0].HasProgress || got[0].JobRate != 0 || !got[1].HasProgress || got[1].JobRate != 17.25 {
		t.Fatal("incorrect valid progress")
	}
	for i, want := range []string{"ID", "未返回", "503"} {
		if got[i+2].HasProgress || !strings.Contains(got[i+2].RawStatusText, want) {
			t.Errorf("unexpected %s", got[i+2].RawStatusText)
		}
	}
}

func TestSPOCProgressAbort(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		client := &http.Client{Transport: spocRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			body := `{"code":401}`
			if calls == 1 {
				body = `{"rows":[{"courseName":"Course","courseInfoId":"i","classId":"c"}]}`
				if cancelled {
					cancel()
				}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		_, err := collectSPOCProgress(ctx, client, "fixture", nil, nil, nil)
		cancel()
		if cancelled && (!errors.Is(err, context.Canceled) || calls != 1) || !cancelled && (!errors.Is(err, errSPOCAuth) || calls != 2) {
			t.Errorf("cancel=%v calls=%d err=%v", cancelled, calls, err)
		}
	}
}
