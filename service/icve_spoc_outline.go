package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type spocOutlineRow struct {
	Name, Title string
	ParentID    json.RawMessage
}
type spocOutlineRows []spocOutlineRow

func (r *spocOutlineRows) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' {
		var env struct{ Data json.RawMessage }
		if err := json.Unmarshal(raw, &env); err != nil {
			return err
		}
		raw = bytes.TrimSpace(env.Data)
	}
	if len(raw) == 0 || raw[0] != '[' {
		return errors.New("教学目录缺少列表")
	}
	return json.Unmarshal(raw, (*[]spocOutlineRow)(r))
}

func fetchSPOCOutline(ctx context.Context, client *http.Client, token string, c CourseVO) ([]string, error) {
	if c.spocInfoID == "" || c.spocClassID == "" {
		return nil, errors.New("缺少课程实例或班级 ID")
	}
	q := url.Values{"courseInfoId": {c.spocInfoID}, "classId": {c.spocClassID}, "parentId": {"0"}}
	path := "/prod-api/spoc/digital/design/student/directory"
	if c.spocAttribute != "3" && c.spocAttribute != "4" {
		if c.CourseID == "" {
			return nil, errors.New("缺少课程 ID")
		}
		q.Set("courseId", c.CourseID)
		q.Set("level", "1")
		path = "/prod-api/spoc/courseDesign/study/record"
	}
	var rows spocOutlineRows
	if err := spocGet(ctx, client, token, "https://"+spocHost+path, q, &rows); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(rows))
	for i, row := range rows {
		if parent := spocID(row.ParentID); parent != "" && parent != "0" {
			continue
		}
		title := strings.TrimSpace(row.Name)
		if title == "" {
			title = strings.TrimSpace(row.Title)
		}
		if title == "" {
			return nil, fmt.Errorf("第 %d 个目录条目缺少名称", i+1)
		}
		names = append(names, strings.Join(strings.Fields(title), " "))
	}
	return names, nil
}
