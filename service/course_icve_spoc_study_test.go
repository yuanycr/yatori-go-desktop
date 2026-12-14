package service

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"testing"
)

// decryptSPOC 是测试用的反向实现，验证加密结果能被同一密钥解开。
func decryptSPOC(t *testing.T, token, encrypted string) []byte {
	t.Helper()
	sum := md5.Sum([]byte(token))
	key := hex.EncodeToString(sum[:])[:16]

	raw, err := url.QueryUnescape(encrypted)
	if err != nil {
		t.Fatalf("URL 解码失败: %v", err)
	}
	blob, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("base64 解码失败: %v", err)
	}
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		t.Fatalf("构造 cipher 失败: %v", err)
	}
	if len(blob)%aes.BlockSize != 0 {
		t.Fatalf("密文长度不是块大小的整数倍: %d", len(blob))
	}
	out := make([]byte, len(blob))
	for i := 0; i < len(blob); i += aes.BlockSize {
		block.Decrypt(out[i:], blob[i:])
	}
	pad := int(out[len(out)-1])
	if pad <= 0 || pad > aes.BlockSize {
		t.Fatalf("填充非法: %d", pad)
	}
	return out[:len(out)-pad]
}

func TestSPOCEncryptRoundTrip(t *testing.T) {
	token := "abc123def456ghi789"
	payload := map[string]any{
		"courseInfoId": "pf77ai2kpqrfwwy2rril6g",
		"classId":      "cls-001",
		"studyTime":    285,
		"sourceId":     "cell-9",
		"totalNum":     270,
		"actualNum":    270,
		"lastNum":      270,
	}

	enc, err := spocEncrypt(token, payload)
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if enc == "" {
		t.Fatal("加密结果为空")
	}

	plain := decryptSPOC(t, token, enc)
	var got map[string]any
	if err := json.Unmarshal(plain, &got); err != nil {
		t.Fatalf("解密后不是合法 JSON: %v (%s)", err, plain)
	}
	if got["sourceId"] != "cell-9" {
		t.Fatalf("sourceId 不一致: %v", got["sourceId"])
	}
	if got["courseInfoId"] != "pf77ai2kpqrfwwy2rril6g" {
		t.Fatalf("courseInfoId 不一致: %v", got["courseInfoId"])
	}
	// 数字会被重新解析成 float64
	if v, ok := got["studyTime"].(float64); !ok || v != 285 {
		t.Fatalf("studyTime 不一致: %v", got["studyTime"])
	}
}

func TestSPOCEncryptDiffersPerToken(t *testing.T) {
	payload := map[string]any{"a": 1}
	x, err := spocEncrypt("token-a", payload)
	if err != nil {
		t.Fatal(err)
	}
	y, err := spocEncrypt("token-b", payload)
	if err != nil {
		t.Fatal(err)
	}
	if x == y {
		t.Fatal("不同 token 应产生不同密文")
	}
}

func TestSPOCTokenFromCookie(t *testing.T) {
	cases := []struct{ cookie, want string }{
		{"Token=ABC; other=1", "ABC"},
		{"other=1; Token=XYZ", "XYZ"},
		{"token=lower", ""}, // 大小写敏感，小写的不算
		{"Token=", ""},      // 空值
		{"", ""},
	}
	for _, c := range cases {
		if got := spocTokenFromCookie(c.cookie); got != c.want {
			t.Fatalf("cookie=%q 期望 %q，实际 %q", c.cookie, c.want, got)
		}
	}
}

func TestSPOCCellTotalNum(t *testing.T) {
	cases := []struct {
		name string
		cell spocCell
		want float64
		fail bool
	}{
		{"图片固定 1", spocCell{FileType: "img"}, 1, false},
		{"图文固定 1", spocCell{FileType: "图文"}, 1, false},
		{"PPT 固定 1 页", spocCell{FileType: "pptx", PageCount: 42}, 1, false},
		{"PDF 固定 1 页", spocCell{FileType: "pdf", PageCount2: 18}, 1, false},
		{"视频取时长", spocCell{FileType: "video", Duration: 613}, 613, false},
		{"音频取 videoTime", spocCell{FileType: "mp3", VideoTime: 95}, 95, false},
		{"DOC 固定 1 页", spocCell{FileType: "doc"}, 1, false},
		{"视频缺时长应失败", spocCell{FileType: "mp4"}, 0, true},
		{"未知类型应失败", spocCell{FileType: "exe"}, 0, true},
	}
	for _, c := range cases {
		got, err := c.cell.totalNum()
		if c.fail {
			if err == nil {
				t.Fatalf("%s：期望报错，实际得到 %v", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s：意外的错误 %v", c.name, err)
		}
		if got != c.want {
			t.Fatalf("%s：期望 %v，实际 %v", c.name, c.want, got)
		}
	}
}

func TestSPOCCellDisplayName(t *testing.T) {
	if got := (spocCell{Name: " 销的作用 "}).displayName(); got != "销的作用" {
		t.Fatalf("应优先用 name 并去空格，实际 %q", got)
	}
	if got := (spocCell{Title: "备用标题"}).displayName(); got != "备用标题" {
		t.Fatalf("name 为空时应回退 title，实际 %q", got)
	}
}
func TestTimeToSeconds(t *testing.T) {
	cases := []struct {
		in   any
		want float64
	}{
		{"01:02:03", 3723},
		{"02:30", 150},
		{"45", 45},
		{123.0, 123},
		{"", 0},
		{"abc", 0},
		{"-5", 0},
	}
	for _, c := range cases {
		if got := timeToSeconds(c.in); got != c.want {
			t.Fatalf("timeToSeconds(%v) 期望 %v，实际 %v", c.in, c.want, got)
		}
	}
}

func TestSPOCMeta(t *testing.T) {
	// 纯 URL
	m := spocCell{FileURL: "https://file.icve.com.cn/a/b.mp4"}.spocMeta()
	if spocMetaString(m, "url") != "https://file.icve.com.cn/a/b.mp4" {
		t.Fatalf("纯 URL 未解析: %v", m)
	}

	// JSON 字符串
	raw := `{"url":"https://x/y.pdf","pageCount":12,"ossGenUrl":"https://z"}`
	m2 := spocCell{FileURL: raw}.spocMeta()
	if spocMetaString(m2, "url") != "https://x/y.pdf" {
		t.Fatalf("JSON 里的 url 未解析: %v", m2)
	}
	if spocMetaString(m2, "ossGenUrl") != "https://z" {
		t.Fatalf("JSON 里的 ossGenUrl 未解析: %v", m2)
	}

	// 空值
	if got := (spocCell{}).spocMeta(); len(got) != 0 {
		t.Fatalf("空 fileUrl 应返回空 map，实际 %v", got)
	}
}

func TestSPOCMetaNestedResources(t *testing.T) {
	raw := `{"courseDesignCellResourceVos":[{"name":"讲义","fileType":"ppt","ossOriUrl":"https://cdn/x.ppsx","pageCount":16}]}`
	cell := spocCell{FileURL: raw, FileType: "ppt"}
	m := cell.spocMeta()
	if spocMetaString(m, "ossOriUrl") != "https://cdn/x.ppsx" {
		t.Fatalf("嵌套资源未合并: %v", m)
	}
	// 文档不统计页数，固定按 1 页
	n, err := cell.resolveTotal(context.Background(), nil, "")
	if err != nil || n != 1 {
		t.Fatalf("文档应固定 1 页，实际 %v err=%v", n, err)
	}
}
