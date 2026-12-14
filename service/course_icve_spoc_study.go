package service

// 职教云（SPOC / zjy2.icve.com.cn）学习提交。
//
// 资源库（zyk.icve.com.cn）和职教云（zjy2.icve.com.cn）是两套完全不同的接口，
// 业务流程不能直接复用：
//
//	资源库：/teacher/courseList/myCourseList + /api/...，Cookie 里是小写 token，
//	        学习分 start → record → finish 三段；
//	职教云：/prod-api/spoc/...，Cookie 里是大小写敏感的 Token，没有 start/finish，
//	        只有一条 studyRecord，且请求体要把 JSON 用 AES-ECB 加密后放进
//	        {"param": "..."}，密钥是 MD5(token) 的前 16 位。
//
// 本文件只补「提交学习记录」这一段；课程列表、个人进度、教学目录复用
// course_icve_spoc.go 与 icve_spoc_outline.go 里已有的实现。

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	consoleConfig "yatori-go-console/config"
)

// spocStudyRecordURL 提交单条学习记录。
//
// 旧接口 /spoc/studyRecord/update 已停用，固定返回「版本已升级」；
// 新接口请求体仍是 {"param": "<加密串>"}。
const spocStudyRecordURL = "https://" + spocHost + "/prod-api/spoc/studyRecord"

// spocOutlinePath 教学目录，level 从 1 开始逐层展开。
const spocOutlinePath = "https://" + spocHost + "/prod-api/spoc/courseDesign/study/record"

// spocCell 是教学目录里的一个节点；有 children 的是目录，没有的是课件。
type spocCell struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Title    string  `json:"title"`
	FileType string  `json:"fileType"`
	FileURL  string  `json:"fileUrl"`
	URLShort string  `json:"urlShort"`
	Speed    float64 `json:"speed"`
	InfoID   string  `json:"courseInfoId"`

	PageCount  float64 `json:"pageCount"`
	PageCount2 float64 `json:"page_count"`
	TotalPage  float64 `json:"totalPage"`
	TotalPages float64 `json:"totalPages"`
	Duration   float64 `json:"duration"`
	VideoTime  float64 `json:"videoTime"`
	AudioTime  float64 `json:"audioTime"`

	Children []spocCell `json:"children"`
}

func (c spocCell) displayName() string {
	if n := strings.TrimSpace(c.Name); n != "" {
		return n
	}
	return strings.TrimSpace(c.Title)
}

// totalNum 返回资源总量：图文固定 1，文档取页数，音视频取秒数。
func (c spocCell) totalNum() (float64, error) {
	ft := strings.ToLower(strings.TrimSpace(c.FileType))

	switch ft {
	case "img", "图文", "png", "jpg", "jpeg", "gif", "webp", "bmp":
		return 1, nil
	case "pdf", "ppt", "pptx", "doc", "docx", "xls", "xlsx":
		// 文档不统计页数，统一按 1 页提交
		return 1, nil
	case "video", "mp4", "avi", "mov", "wmv", "mpg", "mpeg", "flv",
		"m4v", "mkv", "webm", "audio", "mp3", "wav", "m4a", "aac", "flac", "ogg", "wma":
		for _, v := range []float64{c.Duration, c.VideoTime, c.AudioTime} {
			if spocValidNum(v) {
				return v, nil
			}
		}
		return 0, errors.New("平台未提供有效时长")
	}
	return 0, fmt.Errorf("不支持的资源类型 %s", ft)
}

func spocValidNum(v float64) bool {
	return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// spocMeta 解析目录里的 fileUrl 字段。
//
// 这个字段可能是纯 URL，也可能是一段 JSON 字符串（含 url/ossGenUrl/ossOriUrl/
// pageCount/duration 等）。两种都要能读，否则页数和时长就取不到。
func (c spocCell) spocMeta() map[string]any {
	raw := strings.TrimSpace(c.FileURL)
	if raw == "" {
		return map[string]any{}
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return map[string]any{"url": raw}
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return map[string]any{}
	}
	// 有些节点的 fileUrl 是个容器，真正的资源在 courseDesignCellResourceVos /
	// resources 数组里；把第一个资源合并进来，后面取页数/时长才拿得到。
	for _, key := range []string{"courseDesignCellResourceVos", "resources"} {
		arr, ok := m[key].([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			res, ok := item.(map[string]any)
			if !ok {
				continue
			}
			merged := make(map[string]any, len(m)+len(res))
			for k, v := range m {
				merged[k] = v
			}
			for k, v := range res {
				merged[k] = v
			}
			return merged
		}
	}
	return m
}

// 依次尝试若干键，返回第一个非空字符串。
func spocMetaString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// timeToSeconds 把 "01:02:03" / "02:03" / 123 / "123" 统一成秒。
func timeToSeconds(v any) float64 {
	switch x := v.(type) {
	case float64:
		if spocValidNum(x) {
			return x
		}
	case json.Number:
		if f, err := x.Float64(); err == nil && spocValidNum(f) {
			return f
		}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0
		}
		parts := strings.Split(s, ":")
		total := 0.0
		for _, part := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
			if err != nil || f < 0 {
				return 0
			}
			total = total*60 + f
		}
		if spocValidNum(total) {
			return total
		}
	}
	return 0
}

// resolveTotal 取资源总量：先看目录字段，再查平台的两个补充接口。
func (c spocCell) resolveTotal(ctx context.Context, client *http.Client, token string) (float64, error) {
	ft := strings.ToLower(strings.TrimSpace(c.FileType))
	if isSPOCDoc(ft) {
		// 文档不追究页数：平台页图接口经常「正在转换中」，
		// 统一按 1 页提交，平台接受并计完成。
		return 1, nil
	}
	if v, err := c.totalNum(); err == nil {
		return v, nil
	}

	meta := c.spocMeta()
	if spocMediaTypes[ft] {
		for _, k := range []string{"duration", "videoTime", "audioTime"} {
			if v, ok := meta[k]; ok {
				if s := timeToSeconds(v); spocValidNum(s) {
					return s, nil
				}
			}
		}
		fileURL := spocMetaString(meta, "url", "ossGenUrl")
		if fileURL == "" {
			fileURL = c.URLShort
		}
		return spocMediaDuration(ctx, client, token, fileURL)
	}
	return 0, fmt.Errorf("不支持的资源类型 %s", ft)
}

// spocMediaDuration 调官方转码服务取真实时长。
func spocMediaDuration(ctx context.Context, client *http.Client, token, fileURL string) (float64, error) {
	if fileURL == "" {
		return 0, errors.New("音视频缺少文件地址，无法读取时长")
	}
	endpoint := fmt.Sprintf(spocMediaStatusURL, fileURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("取时长失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return 0, fmt.Errorf("取时长返回 HTTP %d", res.StatusCode)
	}
	var payload struct {
		Args struct {
			Duration any `json:"duration"`
		} `json:"args"`
	}
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
		return 0, errors.New("取时长响应无法解析")
	}
	if sec := timeToSeconds(payload.Args.Duration); spocValidNum(sec) {
		return sec, nil
	}
	return 0, errors.New("转码服务没有返回有效时长")
}

const spocMediaStatusURL = "https://urc.icve.com.cn/stage-api/%s/status?productId=86f10208b7aa4d04b36c9600827a8272"

// spocMediaTypes 是需要即时长的类型集合。
var spocMediaTypes = map[string]bool{
	"video": true, "mp4": true, "avi": true, "mov": true, "wmv": true,
	"mpg": true, "mpeg": true, "flv": true, "m4v": true, "mkv": true, "webm": true,
	"audio": true, "mp3": true, "wav": true, "m4a": true, "aac": true,
	"flac": true, "ogg": true, "wma": true,
}

// spocResourceTypes 是可以学习、可以提交记录的资源类型。
// 目录节点（章节、文件夹）的 fileType 是「父节点」之类，不在这里。
var spocResourceTypes = map[string]bool{
	"img": true, "图文": true, "png": true, "jpg": true, "jpeg": true,
	"gif": true, "webp": true, "bmp": true,
	"pdf": true, "ppt": true, "pptx": true, "doc": true, "docx": true,
	"xls": true, "xlsx": true,
	"video": true, "mp4": true, "avi": true, "mov": true, "wmv": true,
	"mpg": true, "mpeg": true, "flv": true, "m4v": true, "mkv": true, "webm": true,
	"audio": true, "mp3": true, "wav": true, "m4a": true, "aac": true,
	"flac": true, "ogg": true, "wma": true,
}

func isSPOCDoc(fileType string) bool {
	switch strings.ToLower(strings.TrimSpace(fileType)) {
	case "pdf", "ppt", "pptx", "doc", "docx", "xls", "xlsx":
		return true
	}
	return false
}

func isSPOCResource(fileType string) bool {
	return spocResourceTypes[strings.ToLower(strings.TrimSpace(fileType))]
}

// spocTokenFromCookie 取出职教云专用的 Token。
//
// 这个 cookie 名大小写敏感，资源库那边的小写 token 在这里无效。
func spocTokenFromCookie(cookie string) string {
	r := &http.Request{Header: make(http.Header)}
	r.Header.Set("Cookie", cookie)
	if c, err := r.Cookie("Token"); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}

// spocEncrypt 按平台约定加密请求体：
// key = MD5(token) 的十六进制前 16 位（当 ASCII 用），AES-ECB + PKCS7，
// 结果 base64 后再 URL 转义。
func spocEncrypt(token string, payload any) (string, error) {
	sum := md5.Sum([]byte(token))
	key := hex.EncodeToString(sum[:])[:16]

	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}
	pad := aes.BlockSize - len(raw)%aes.BlockSize
	buf := make([]byte, len(raw)+pad)
	copy(buf, raw)
	for i := len(raw); i < len(buf); i++ {
		buf[i] = byte(pad)
	}
	out := make([]byte, len(buf))
	for i := 0; i < len(buf); i += aes.BlockSize {
		block.Encrypt(out[i:], buf[i:])
	}
	return url.QueryEscape(base64.StdEncoding.EncodeToString(out)), nil
}

// spocSubmitStudy 提交一条学习记录。
func spocSubmitStudy(ctx context.Context, client *http.Client, token string,
	infoID, classID, sourceID string, studyTime, totalNum float64) error {

	if infoID == "" || classID == "" || sourceID == "" {
		return errors.New("缺少课程实例、班级或资源 ID")
	}
	if !spocValidNum(studyTime) || !spocValidNum(totalNum) {
		return errors.New("学习时长或资源总量无效")
	}

	param, err := spocEncrypt(token, map[string]any{
		"courseInfoId": infoID,
		"classId":      classID,
		"studyTime":    studyTime,
		"sourceId":     sourceID,
		"totalNum":     totalNum,
		"actualNum":    totalNum,
		"lastNum":      totalNum,
	})
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{"param": param})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, spocStudyRecordURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("log-equipment", "3")
	req.Header.Set("Referer", "https://"+spocHost+"/study/v2/course")

	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("职教云请求失败：%w", err)
	}
	defer res.Body.Close()

	if res.StatusCode == 401 || res.StatusCode == 403 {
		return errSPOCAuth
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("职教云返回 HTTP %d", res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return errors.New("职教云响应读取失败")
	}
	var env struct {
		Code    json.Number `json:"code"`
		Msg     string      `json:"msg"`
		Message string      `json:"message"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return errors.New("职教云响应不是可识别的 JSON")
	}
	switch env.Code.String() {
	case "200", "":
		return nil
	case "401", "403":
		return errSPOCAuth
	default:
		msg := env.Msg
		if msg == "" {
			msg = env.Message
		}
		if msg != "" {
			return fmt.Errorf("职教云返回业务码 %s：%s", env.Code, msg)
		}
		return fmt.Errorf("职教云返回业务码 %s", env.Code)
	}
}

// spocGetRows 读取教学目录。
//
// 与 spocGet 的区别：这个接口可能返回裸数组，也可能包一层 {code,data}，
// 这里都兼容，免得目录结构变化时整门课失败。
func spocGetRows(ctx context.Context, client *http.Client, token, endpoint string,
	q url.Values, dest any) error {

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("log-equipment", "3")
	req.Header.Set("Referer", "https://"+spocHost+"/study/v2/course")

	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("职教云请求失败：%w", err)
	}
	defer res.Body.Close()

	if res.StatusCode == 401 || res.StatusCode == 403 {
		return errSPOCAuth
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("职教云返回 HTTP %d", res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return errors.New("职教云响应读取失败")
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var env struct {
			Code json.Number     `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return errors.New("职教云响应不是可识别的 JSON")
		}
		switch env.Code.String() {
		case "200", "":
		case "401", "403":
			return errSPOCAuth
		default:
			return fmt.Errorf("职教云返回业务码 %s", env.Code)
		}
		if len(env.Data) == 0 {
			return nil
		}
		trimmed = bytes.TrimSpace(env.Data)
	}
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return errors.New("教学目录缺少列表")
	}
	return json.Unmarshal(trimmed, dest)
}

// collectSPOCLeaves 递归展开教学目录，收集所有真正的课件。
//
// 目录是多层的：一级是章节、二级是节、三级才是课件，部分课程还有四级。
// 章节节点的 fileType 是「父节点」之类的值，不能当课件提交，必须继续往下钻；
// 只有 fileType 命中资源类型的节点才是叶子。
func collectSPOCLeaves(ctx context.Context, client *http.Client, token string,
	c CourseVO, parentID string, level, depth int, out *[]spocCell) error {

	if depth > 5 {
		return nil
	}
	q := url.Values{
		"courseInfoId": {c.spocInfoID},
		"classId":      {c.spocClassID},
		"parentId":     {parentID},
		"level":        {strconv.Itoa(level)},
	}
	if c.CourseID != "" {
		q.Set("courseId", c.CourseID)
	}

	var rows []spocCell
	if err := spocGetRows(ctx, client, token, spocOutlinePath, q, &rows); err != nil {
		return err
	}
	if spocDebug() {
		types := make([]string, 0, len(rows))
		for _, r := range rows {
			types = append(types, fmt.Sprintf("%s(%s)", r.displayName(), r.FileType))
		}
		spocDebugf("目录 level=%d parent=%s 返回 %d 条：%s", level, parentID, len(rows), strings.Join(types, ", "))
	}

	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		// 资源节点：直接收下
		if isSPOCResource(row.FileType) {
			if spocDebug() {
				raw, _ := json.Marshal(row)
				if len(raw) > 600 {
					raw = raw[:600]
				}
				spocDebugf("资源节点 %s: %s", row.displayName(), string(raw))
			}
			*out = append(*out, row)
			continue
		}
		// 目录节点：继续往下钻
		before := len(*out)
		if err := collectSPOCLeaves(ctx, client, token, c, row.ID, level+1, depth+1, out); err != nil {
			return err
		}
		if spocDebug() && len(*out) == before {
			spocDebugf("目录节点 %s（type=%s）下面没有资源", row.displayName(), row.FileType)
		}
	}
	return nil
}

func spocDebug() bool { return os.Getenv("YATORI_SPOC_DEBUG") != "" }

// spocDebugEmit 把调试输出接到调用方的日志通道上，否则 GUI 的日志中心看不到。
var spocDebugEmit func(string)

func spocDebugf(format string, args ...any) {
	if !spocDebug() {
		return
	}
	msg := fmt.Sprintf(format, args...)
	if spocDebugEmit != nil {
		spocDebugEmit(msg)
		return
	}
	fmt.Fprintln(os.Stderr, "[SPOC-DBG] "+msg)
}

// RunSPOCStudy 在职教云账号上执行学习任务。
//
// 与资源库不同，这里没有 start/finish，只有一条 studyRecord；平台按提交的
// 学习时长累加进度，最终进度以刷新后的平台数据为准。
func RunSPOCStudy(setting consoleConfig.Setting, user consoleConfig.User, emit emitFn) error {
	log := func(name, msg string) {
		if emit != nil {
			emit("%s", formatSPOCLog(user.Account, name, "", msg))
		}
	}

	if spocDebug() && emit != nil {
		prev := spocDebugEmit
		spocDebugEmit = func(msg string) { emit("%s", formatSPOCLog(user.Account, "", "", "[SPOC-DBG] "+msg)) }
		defer func() { spocDebugEmit = prev }()
	}

	token := spocTokenFromCookie(user.Password)
	if token == "" {
		return errors.New("缺少职教云登录状态（Cookie 里没有 Token），请重新登录职教云")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := &http.Client{Timeout: 20 * time.Second}
	courses, err := fetchSPOCCourses(ctx, client, token)
	if err != nil {
		return err
	}
	log("", fmt.Sprintf("职教云课程：%d 门", len(courses)))

	totalSubmitted, totalFailed, totalSkipped := 0, 0, 0
	started := 0
	for _, c := range courses {
		if err := ctx.Err(); err != nil {
			return err
		}
		if reason := icveCourseSkipReason(user, c.CourseName); reason != "" {
			log(c.CourseName, "已跳过："+reason)
			continue
		}
		log(c.CourseName, "开始学习")
		started++

		var leaves []spocCell
		if err := collectSPOCLeaves(ctx, client, token, c, "0", 1, 0, &leaves); err != nil {
			if errors.Is(err, errSPOCAuth) {
				return err
			}
			log(c.CourseName, "读取教学目录失败："+err.Error())
			totalFailed++
			continue
		}
		log(c.CourseName, fmt.Sprintf("课件 %d 个", len(leaves)))
		if len(leaves) == 0 {
			log(c.CourseName, "教学目录里没有课件")
			totalFailed++
			continue
		}

		submitted, failed, skipped := 0, 0, 0
		for _, cell := range leaves {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := cell.displayName()
			if cell.Speed >= 100 {
				skipped++
				continue
			}
			total, err := cell.resolveTotal(ctx, client, token)
			if err != nil {
				log(name, "跳过："+err.Error())
				skipped++
				continue
			}
			studyTime := total + 15
			if ft := strings.ToLower(strings.TrimSpace(cell.FileType)); ft == "img" || ft == "图文" {
				studyTime = 15
			}

			if err := spocSubmitStudy(ctx, client, token, c.spocInfoID, c.spocClassID,
				cell.ID, studyTime, total); err != nil {
				if errors.Is(err, errSPOCAuth) {
					return err
				}
				log(name, "提交失败："+err.Error())
				failed++
				continue
			}
			submitted++
			if isSPOCDoc(cell.FileType) {
				log(name, fmt.Sprintf("学习记录提交成功（%s）", cell.FileType))
			} else {
				log(name, fmt.Sprintf("学习记录提交成功（%s %.0f/%.0f）", cell.FileType, studyTime, total))
			}

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(6 * time.Second):
			}
		}
		log(c.CourseName, fmt.Sprintf("完成：提交 %d｜失败 %d｜跳过 %d", submitted, failed, skipped))
		totalSubmitted += submitted
		totalFailed += failed
		totalSkipped += skipped
	}

	if started == 0 {
		return errors.New("职教云没有可学习的课程（可能被课程筛选跳过）")
	}
	log("", fmt.Sprintf("全部结束：提交 %d｜失败 %d｜跳过 %d", totalSubmitted, totalFailed, totalSkipped))

	// 有失败就不能报成功，否则界面会把「一条都没提交」当成任务完成。
	if totalFailed > 0 {
		return fmt.Errorf("职教云学习未全部完成：提交 %d｜失败 %d｜跳过 %d",
			totalSubmitted, totalFailed, totalSkipped)
	}
	if totalSubmitted == 0 && totalSkipped == 0 {
		return errors.New("职教云没有提交任何学习记录（课件可能已全部完成或目录为空）")
	}
	return nil
}
