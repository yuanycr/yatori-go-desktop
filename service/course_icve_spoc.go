package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	consoleConfig "yatori-go-console/config"
)

const spocHost = "zjy2.icve.com.cn"
const spocListURL = "https://" + spocHost + "/prod-api/spoc/courseInfoStudent/myCourseListNew"

func isSPOCPortal(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, spocHost) && u.User == nil
}

func IsSPOCAccount(kind, rawURL string) bool { return kind == "ICVE" && isSPOCPortal(rawURL) }

func SyncSPOCProgress(ctx context.Context, user consoleConfig.User, emit emitFn) error {
	log := func(name, msg string) {
		if emit != nil {
			emit("%s", formatSPOCLog(user.Account, name, "", msg))
		}
	}
	log("", "开始同步职教云个人学习进度")
	known := 0
	skipped := 0
	outlineFailures := 0
	rows, err := readSPOCProgress(ctx, user.Password, func(name string) string {
		reason := icveCourseSkipReason(user, name)
		if reason != "" {
			log(name, "已跳过："+reason)
			skipped++
		}
		return reason
	}, func(c CourseVO) {
		if c.HasProgress {
			known++
		}
		log(c.CourseName, c.RawStatusText)
	}, func(course string, names []string, err error) {
		if err != nil {
			outlineFailures++
			log(course, "教学目录未取得："+err.Error())
			return
		}
		log(course, fmt.Sprintf("教学目录：%d 个一级条目", len(names)))
		for i, name := range names {
			log(course, fmt.Sprintf("  %d. %s", i+1, name))
		}
	})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		if skipped > 0 {
			return fmt.Errorf("课程筛选后没有要同步的课程（跳过 %d 门）", skipped)
		}
		return fmt.Errorf("职教云目录为空，没有可同步的课程")
	}
	summary := fmt.Sprintf("职教云进度同步：已读取 %d/%d 门，未取得 %d 门，筛选跳过 %d 门", known, len(rows), len(rows)-known, skipped)
	summary += fmt.Sprintf("，教学目录失败 %d 门", outlineFailures)
	if known != len(rows) || outlineFailures > 0 {
		return errors.New(summary + "；原因见逐课日志")
	}
	log("", summary)
	return nil
}

type spocOutlineReport func(course string, names []string, err error)

func collectSPOCProgress(ctx context.Context, client *http.Client, token string, skip func(string) string, report func(CourseVO), outline spocOutlineReport) ([]CourseVO, error) {
	rows, err := fetchSPOCCourses(ctx, client, token)
	if err != nil {
		return nil, err
	}
	out := make([]CourseVO, 0, len(rows))
	for _, c := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if skip != nil && skip(c.CourseName) != "" {
			continue
		}
		rate, err := spocStudySpeed(ctx, client, token, &c)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errSPOCAuth) {
			return nil, err
		}
		if err != nil {
			c.RawStatusText = err.Error()
		} else {
			c.HasProgress, c.JobRate = true, rate
			c.RawStatusText = "平台个人进度：" + strconv.FormatFloat(rate, 'f', -1, 64) + "%"
		}
		if report != nil {
			report(c)
		}
		if outline != nil && c.spocCriteria != "0" {
			names, outlineErr := fetchSPOCOutline(ctx, client, token, c)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(outlineErr, errSPOCAuth) {
				return nil, outlineErr
			}
			outline(c.CourseName, names, outlineErr)
		}
		out = append(out, c)
	}
	return out, nil
}

func spocStudySpeed(ctx context.Context, client *http.Client, token string, c *CourseVO) (float64, error) {
	if c.spocClassID == "" || c.spocInfoID == "" {
		return 0, errors.New("课程目录缺少课程实例或班级 ID，未查询个人进度")
	}
	q := url.Values{"classId": {c.spocClassID}, "courseInfoId": {c.spocInfoID}}
	var res struct {
		Data struct {
			StudySpeed                  json.RawMessage
			ClassId, CourseInfoId       json.RawMessage
			CourseAttribute, IsCriteria json.RawMessage
		}
	}
	if err := spocGet(ctx, client, token, "https://"+spocHost+"/prod-api/spoc/courseInfo/stuCourseInfo", q, &res); err != nil {
		return 0, err
	}
	if id := spocID(res.Data.ClassId); id != "" && id != c.spocClassID {
		return 0, errors.New("详情班级与目录不一致")
	}
	if id := spocID(res.Data.CourseInfoId); id != "" && id != c.spocInfoID {
		return 0, errors.New("详情课程实例与目录不一致")
	}
	if a := spocID(res.Data.CourseAttribute); a != "" {
		c.spocAttribute = a
	}
	if k := spocID(res.Data.IsCriteria); k != "" {
		c.spocCriteria = k
	}
	value := strings.TrimSpace(spocID(res.Data.StudySpeed))
	if value == "" {
		return 0, errors.New("平台未返回个人进度")
	}
	rate, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(value, "%")), 64)
	if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate > 100 {
		return 0, errors.New("平台返回的个人进度无效")
	}
	return rate, nil
}

// The student portal uses its own case-sensitive Token cookie; the lower-case
// token for the resource library is not interchangeable. Send only the token
// required by this endpoint, never the complete stored cookie string.
func getSPOCCourses(cookie string) ([]CourseVO, error) {
	return readSPOCProgress(context.Background(), cookie, nil, nil, nil)
}

func readSPOCProgress(parent context.Context, cookie string, skip func(string) string, report func(CourseVO), outline spocOutlineReport) ([]CourseVO, error) {
	r := &http.Request{Header: make(http.Header)}
	r.Header.Set("Cookie", cookie)
	c, err := r.Cookie("Token")
	if err != nil || c.Value == "" {
		return nil, fmt.Errorf("缺少职教云登录状态，请在账号管理中通过职教云网页重新登录并更新 Cookie")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return collectSPOCProgress(ctx, client, c.Value, skip, report, outline)
}

var errSPOCAuth = errors.New("职教云登录状态已失效或没有查看权限，请重新登录职教云")

func spocGet(ctx context.Context, client *http.Client, token, endpoint string, q url.Values, dest interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("log-equipment", "3")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", "https://"+spocHost+"/study/v2/course")
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("职教云请求失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode/100 == 3 {
		return errSPOCAuth
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("职教云返回 HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if err != nil || len(body) > 2<<20 {
		return fmt.Errorf("职教云响应不完整或过大")
	}
	var envelope struct{ Code json.Number }
	if _, ok := dest.(*spocOutlineRows); ok && bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		return json.Unmarshal(body, dest)
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("职教云响应不是可识别的 JSON，请确认网页登录状态")
	}
	switch envelope.Code.String() {
	case "200", "":
	case "401", "403":
		return errSPOCAuth
	default:
		return fmt.Errorf("职教云返回业务码 %s", envelope.Code)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("职教云响应字段格式不符")
	}
	return nil
}

func fetchSPOCCourses(ctx context.Context, client *http.Client, token string) ([]CourseVO, error) {
	const size = 9 // default page size in the student "我的课程" view
	out := []CourseVO{}
	for page := 1; page <= 200; page++ {
		q := url.Values{"pageNum": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}, "courseName": {""}, "isCriteria": {""}}
		var data struct {
			Total *json.Number
			Rows  []struct {
				Id, CourseId, CourseInfoId, ClassId json.RawMessage
				CourseAttribute, IsCriteria         json.RawMessage
				CourseName, PresidingTeacher        string
			}
		}
		if err := spocGet(ctx, client, token, spocListURL, q, &data); err != nil {
			return nil, err
		}
		if data.Rows == nil {
			return nil, fmt.Errorf("职教云响应缺少 rows，不能判断课程数量")
		}
		for _, row := range data.Rows {
			if strings.TrimSpace(row.CourseName) == "" {
				return nil, fmt.Errorf("职教云课程缺少名称（第 %d 页）", page)
			}
			id := spocID(row.CourseId)
			info := spocID(row.CourseInfoId)
			detailInfo := info
			if info == "" {
				info = spocID(row.Id)
			}
			classID := spocID(row.ClassId)
			key := fmt.Sprintf("spoc:%s:%s:%s", url.QueryEscape(id), url.QueryEscape(info), url.QueryEscape(classID))
			if detailInfo == "" || classID == "" {
				key = fmt.Sprintf("spoc:unknown:%d", len(out))
			}
			out = append(out, CourseVO{Entry: "SPOC", spocInfoID: detailInfo, spocClassID: classID, spocAttribute: spocID(row.CourseAttribute), spocCriteria: spocID(row.IsCriteria), Platform: "ICVE", Key: key, CourseID: id, CourseName: row.CourseName, CourseTeacher: row.PresidingTeacher, RawStatusText: "职教云课程目录"})
		}
		if data.Total != nil {
			n, err := data.Total.Int64()
			if err != nil || n < 0 || int64(len(out)) > n {
				return nil, fmt.Errorf("职教云返回的课程总数不一致，请刷新")
			}
			if int64(len(out)) == n {
				return out, nil
			}
			if len(data.Rows) == 0 {
				return nil, fmt.Errorf("职教云分页缺失：仅返回 %d/%d 门，请刷新", len(out), n)
			}
		} else if len(data.Rows) < size {
			return out, nil
		}
	}
	return nil, fmt.Errorf("职教云课程分页超过读取上限")
}

func spocID(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}
