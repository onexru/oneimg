package images

// PicGo 兼容层：对外提供兰空图床（Lsky Pro）v2 风格的接口，
// 让 PicGo 客户端现有插件（web-uploader / lankong）无需专用插件即可对接。
//
//   POST   /api/v1/upload       multipart 字段 file，鉴权 Authorization: Bearer <API Token>
//   DELETE /api/v1/images/:id   配合 lankong 插件的 Sync Delete
//
// 请求处理完全复用 OneImg 自己的上传/删除实现（配额、存储同步、错误码、
// 并发槽位都保持一致），只在响应层做一次 OneImg -> Lsky 的格式转换。
// 采用捕获响应的中间件而不是复制一份上传逻辑，避免两套实现日后漂移。

import (
	"bytes"
	"encoding/json"
	"fmt"
	htmlpkg "html"
	"net/http"
	"net/url"
	"path"
	"strings"

	"oneimg/backend/models"
	"oneimg/backend/utils/settings"

	"github.com/gin-gonic/gin"
)

// lskyResponse 是 Lsky Pro v2 的响应外壳。
// 业务失败时 Lsky 约定 HTTP 状态码仍为 200、status=false、data 为空对象。
type lskyResponse struct {
	Status  bool   `json:"status"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

type lskyEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type lskyUploadBatch struct {
	Files []lskySourceFile `json:"files"`
}

type lskySourceFile struct {
	Success       bool   `json:"success"`
	Message       string `json:"message"`
	ErrorCode     string `json:"error_code"`
	ID            int    `json:"id"`
	URL           string `json:"url"`
	ThumbnailURL  string `json:"thumbnail_url"`
	Storage       string `json:"storage"`
	FileName      string `json:"filename"`
	FileSize      int64  `json:"file_size"`
	ThumbnailSize int64  `json:"thumbnail_size"`
	MimeType      string `json:"mime_type"`
}

type lskyLinks struct {
	URL              string `json:"url"`
	ThumbnailURL     string `json:"thumbnail_url"`
	HTML             string `json:"html"`
	BBCode           string `json:"bbcode"`
	Markdown         string `json:"markdown"`
	MarkdownWithLink string `json:"markdown_with_link"`
	DeleteURL        string `json:"delete_url"`
}

type lskyUploadData struct {
	Key        int       `json:"key"`
	Name       string    `json:"name"`
	Pathname   string    `json:"pathname"`
	OriginName string    `json:"origin_name"`
	Size       float64   `json:"size"`
	MimeType   string    `json:"mimetype"`
	Extension  string    `json:"extension"`
	MD5        string    `json:"md5"`
	SHA1       string    `json:"sha1"`
	Links      lskyLinks `json:"links"`
}

// lskyCaptureWriter 把上游（OneImg 控制器/中间件）写出的响应暂存到内存。
// 上传与删除接口只返回很小的 JSON，不涉及流式响应，缓冲开销可以忽略。
type lskyCaptureWriter struct {
	gin.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *lskyCaptureWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

// WriteHeaderNow 刻意不落盘：所有内容等转换完成后再一次性写给真实客户端。
func (w *lskyCaptureWriter) WriteHeaderNow() {}

func (w *lskyCaptureWriter) Flush() {}

func (w *lskyCaptureWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(b)
}

func (w *lskyCaptureWriter) WriteString(s string) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.WriteString(s)
}

func (w *lskyCaptureWriter) Status() int { return w.status }

func (w *lskyCaptureWriter) Size() int { return w.body.Len() }

func (w *lskyCaptureWriter) Written() bool { return w.status != 0 || w.body.Len() > 0 }

// LskyCompat 包裹在鉴权中间件外层：这样鉴权失败、限流等提前返回的响应
// 也会被转换成 Lsky 的 {status:false, message, data:{}} 结构，PicGo 插件
// 能直接把 message 展示给用户，而不是只看到一串非 2xx 状态码。
func LskyCompat() gin.HandlerFunc {
	return func(c *gin.Context) {
		original := c.Writer
		capture := &lskyCaptureWriter{ResponseWriter: original}
		c.Writer = capture
		defer func() { c.Writer = original }()

		c.Next()
		c.Writer = original

		status := capture.status
		if status == 0 {
			status = http.StatusOK
		}
		body := capture.body.Bytes()
		if len(body) == 0 {
			original.WriteHeader(status)
			return
		}

		setting, err := settings.GetSettings()
		if err != nil {
			setting = models.Settings{}
		}
		converted, ok := convertOneImgToLsky(c.Request.Method, c.Request.URL.Path, status, body, setting, getRequestBaseURL(c))
		if !ok {
			original.WriteHeader(status)
			_, _ = original.Write(body)
			return
		}
		payload, err := json.Marshal(converted)
		if err != nil {
			original.WriteHeader(status)
			_, _ = original.Write(body)
			return
		}
		original.Header().Set("Content-Type", "application/json; charset=utf-8")
		original.Header().Del("Content-Length")
		original.WriteHeader(http.StatusOK)
		_, _ = original.Write(payload)
	}
}

func lskyFailure(message string) lskyResponse {
	if strings.TrimSpace(message) == "" {
		message = "上传失败"
	}
	return lskyResponse{Status: false, Message: message, Data: map[string]any{}}
}

// convertOneImgToLsky 把 OneImg 的统一响应翻译成 Lsky Pro v2 响应。
// 第二个返回值为 false 表示响应不是 OneImg 的 JSON 结构，应原样透传。
func convertOneImgToLsky(method, requestPath string, httpStatus int, body []byte, setting models.Settings, baseURL string) (lskyResponse, bool) {
	var env lskyEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return lskyResponse{}, false
	}
	if env.Code == 0 && env.Message == "" {
		return lskyResponse{}, false
	}

	// 删除：lankong Sync Delete 只检查 body.status 与 body.message。
	if method == http.MethodDelete && strings.HasPrefix(requestPath, "/api/v1/images/") {
		if httpStatus >= 200 && httpStatus < 300 && env.Code == 200 {
			message := env.Message
			if strings.TrimSpace(message) == "" {
				message = "删除成功"
			}
			return lskyResponse{Status: true, Message: message, Data: map[string]any{}}, true
		}
		return lskyFailure(env.Message), true
	}

	var batch lskyUploadBatch
	if len(env.Data) > 0 && string(env.Data) != "null" {
		_ = json.Unmarshal(env.Data, &batch)
	}

	if httpStatus >= 200 && httpStatus < 300 && env.Code == 200 {
		for _, file := range batch.Files {
			if file.Success {
				return buildLskyUploadSuccess(file, setting, baseURL), true
			}
		}
		if len(batch.Files) > 0 {
			return lskyFailure(firstFileMessage(batch.Files, "上传失败")), true
		}
		message := env.Message
		if strings.TrimSpace(message) == "" {
			message = "上传成功"
		}
		return lskyResponse{Status: true, Message: message, Data: map[string]any{}}, true
	}

	message := env.Message
	if fileMsg := firstFileMessage(batch.Files, ""); fileMsg != "" {
		message = fileMsg
	}
	return lskyFailure(message), true
}

func firstFileMessage(files []lskySourceFile, fallback string) string {
	for _, file := range files {
		if strings.TrimSpace(file.Message) != "" {
			return file.Message
		}
	}
	return fallback
}

func buildLskyUploadSuccess(file lskySourceFile, setting models.Settings, baseURL string) lskyResponse {
	imageURL := absoluteLskyURL(file.URL, file.Storage, setting, baseURL)
	thumbnailURL := absoluteLskyURL(file.ThumbnailURL, file.Storage, setting, baseURL)
	if thumbnailURL == "" {
		thumbnailURL = imageURL
	}

	fileName := strings.TrimSpace(file.FileName)
	if fileName == "" {
		fileName = lskyPathname(imageURL)
	}
	ext := strings.TrimPrefix(path.Ext(fileName), ".")
	name := strings.TrimSuffix(fileName, path.Ext(fileName))
	if name == "" {
		name = fileName
	}

	imageHTML := fmt.Sprintf(`<img src="%s" alt="%s" />`, imageURL, htmlpkg.EscapeString(fileName))
	markdown := fmt.Sprintf("![%s](%s)", fileName, imageURL)
	links := lskyLinks{
		URL:              imageURL,
		ThumbnailURL:     thumbnailURL,
		HTML:             htmlpkg.EscapeString(imageHTML),
		BBCode:           fmt.Sprintf("[img]%s[/img]", imageURL),
		Markdown:         markdown,
		MarkdownWithLink: fmt.Sprintf("[%s](%s)", markdown, imageURL),
	}

	return lskyResponse{
		Status:  true,
		Message: "上传成功",
		Data: lskyUploadData{
			Key:        file.ID,
			Name:       name,
			Pathname:   lskyPathname(file.URL),
			OriginName: fileName,
			Size:       float64(file.FileSize) / 1024,
			MimeType:   file.MimeType,
			Extension:  ext,
			Links:      links,
		},
	}
}

// absoluteLskyURL 把上传结果里的相对地址补成绝对地址。
// OneImg 的上传响应里 URL 可能是 /uploads/...，直接写进 Markdown 不可用；
// 这里按 APP_URL（getRequestBaseURL 的取值）补全，并沿用 S3 直链域名配置。
func absoluteLskyURL(raw, storage string, setting models.Settings, baseURL string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	resolved := applyPublicImageURL(setting, storage, setting.DefaultStorage, raw)
	if strings.HasPrefix(resolved, "http://") || strings.HasPrefix(resolved, "https://") {
		return resolved
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return resolved
	}
	if !strings.HasPrefix(resolved, "/") {
		resolved = "/" + resolved
	}
	return baseURL + resolved
}

// lskyPathname 从图片地址中取出不含前导斜杠的存储路径，对应 Lsky 的 pathname。
func lskyPathname(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Path != "" {
		raw = parsed.Path
	}
	return strings.TrimPrefix(raw, "/")
}
