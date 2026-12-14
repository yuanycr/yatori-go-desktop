package service

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	icveAction "github.com/yatori-dev/yatori-go-core/aggregation/icve"
	icveApi "github.com/yatori-dev/yatori-go-core/api/icve"
)

// Decode only explicit list containers. A missing list, a login page and a
// valid empty array must not produce the same result.
func decodeICVECourses(raw string) ([]icveStudentCourseItem, error) {
	var v any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&v); err != nil || !json.Valid([]byte(raw)) {
		return nil, fmt.Errorf("课程接口未返回有效 JSON")
	}
	if env, ok := v.(map[string]any); ok {
		if code, exists := env["code"]; exists {
			switch fmt.Sprint(code) {
			case "0", "200":
			case "401", "403":
				return nil, fmt.Errorf("课程接口拒绝访问（code=%v），请核对网页登录状态和账号权限", code)
			default:
				return nil, fmt.Errorf("课程接口返回错误（code=%s）", receiptText(fmt.Sprint(code)))
			}
		}
	}
	var rows func(any, int) ([]any, bool)
	rows = func(v any, depth int) ([]any, bool) {
		if arr, ok := v.([]any); ok {
			return arr, true
		}
		object, ok := v.(map[string]any)
		if !ok || depth >= 5 {
			return nil, false
		}
		foundEmpty := false
		for _, k := range []string{"rows", "data", "list", "records", "items"} {
			if a, found := rows(object[k], depth+1); found {
				if len(a) > 0 {
					return a, true
				}
				foundEmpty = true
			}
		}
		return nil, foundEmpty
	}
	list, ok := rows(v, 0)
	if !ok {
		return nil, fmt.Errorf("无法识别课程列表结构：没有找到课程数组")
	}
	if len(list) == 0 {
		return []icveStudentCourseItem{}, nil
	}
	items := make([]icveStudentCourseItem, 0, len(list))
	for _, row := range list {
		m, _ := row.(map[string]any)
		field := func(k string) string {
			switch x := m[k].(type) {
			case string:
				return strings.TrimSpace(x)
			case json.Number:
				return x.String()
			}
			return ""
		}
		i := icveStudentCourseItem{Id: field("id"), CourseId: field("courseId"), CourseInfoId: field("courseInfoId"), CourseName: field("courseName"), Name: field("name"), CourseInfoName: field("courseInfoName"), ProjectGroupId: field("projectGroupId"), Status: field("status"), WeekStr: field("weekStr"), SchoolName: field("schoolName"), TeacherName: field("teacherName")}
		if i.CourseId != "" && i.CourseInfoId != "" && i.displayName() != "" {
			items = append(items, i)
		}
	}
	if len(items) != len(list) {
		return items, fmt.Errorf("%d/%d 条课程缺少标识或名称", len(list)-len(items), len(list))
	}
	return items, nil
}

func readICVECatalog(cache *icveApi.IcveUserCache) ([]icveAction.IcveCourse, error) {
	items, err := icveFetchStudentCourses(cache)
	if err != nil {
		return nil, err
	}
	out := make([]icveAction.IcveCourse, 0, len(items))
	for _, i := range items {
		week := i.WeekStr
		if week == "" {
			week = i.CourseInfoName
		}
		out = append(out, icveAction.IcveCourse{Id: i.Id, CourseId: i.CourseId, CourseInfoId: i.CourseInfoId, CourseName: i.displayName(), WeekStr: week, SchoolName: i.SchoolName, TeacherName: i.TeacherName, Status: i.Status, CourseType: "资源库"})
	}
	return out, nil
}

func fetchICVECatalogPage(cache *icveApi.IcveUserCache, address string) (string, error) {
	return icveGET(cache, address, 10*time.Second)
}

func readResourceCoursePages(address string, get func(string) (string, error)) ([]icveStudentCourseItem, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	size, err := strconv.Atoi(q.Get("pageSize"))
	if err != nil || size <= 0 {
		return nil, fmt.Errorf("资源库分页大小无效")
	}
	var out []icveStudentCourseItem
	seen := map[[2]string]bool{}
	for page := 1; page <= 200; page++ {
		q.Set("pageNum", strconv.Itoa(page))
		u.RawQuery = q.Encode()
		raw, err := get(u.String())
		if err != nil {
			return out, err
		}
		rows, err := decodeICVECourses(raw)
		if err != nil {
			return out, err
		}
		var meta struct{ Total *json.Number }
		var total int64 = -1
		if strings.HasPrefix(strings.TrimSpace(raw), "{") {
			if err := json.Unmarshal([]byte(raw), &meta); err != nil {
				return out, fmt.Errorf("课程总数字段无效")
			}
			if meta.Total != nil {
				total, err = meta.Total.Int64()
				if err != nil || total < 0 {
					return out, fmt.Errorf("课程总数无效")
				}
			}
		}
		before := len(out)
		for _, row := range rows {
			k := [2]string{row.CourseId, row.CourseInfoId}
			if !seen[k] {
				seen[k] = true
				out = append(out, row)
			}
		}
		if total >= 0 && int64(len(out)) > total {
			return out, fmt.Errorf("资源库分页总数不一致")
		}
		if total >= 0 && int64(len(out)) == total || total < 0 && len(rows) < size {
			return out, nil
		}
		if before == len(out) {
			return out, fmt.Errorf("资源库第 %d 页未返回新课程", page)
		}
	}
	return out, fmt.Errorf("资源库目录超过分页上限")
}
