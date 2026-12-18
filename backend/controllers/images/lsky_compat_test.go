package images

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"oneimg/backend/config"
	"oneimg/backend/models"

	"github.com/gin-gonic/gin"
)

func TestConvertOneImgUploadToLsky(t *testing.T) {
	setting := models.Settings{}
	body := []byte(`{
		"code": 200,
		"message": "上传成功",
		"data": {
			"count": 1,
			"failed_count": 0,
			"sync_targets": 0,
			"files": [{
				"success": true,
				"id": 42,
				"folder_id": 0,
				"url": "/uploads/2026/12/shot.webp",
				"thumbnail_url": "/uploads/2026/12/thumbnails/shot.webp",
				"storage": "default",
				"filename": "shot.webp",
				"file_size": 20480,
				"mime_type": "image/webp",
				"width": 1200,
				"height": 800
			}]
		}
	}`)

	resp, ok := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusOK, body, setting, "https://img.example.com")
	if !ok {
		t.Fatal("标准 OneImg 上传响应应被识别并转换")
	}
	if !resp.Status || resp.Message != "上传成功" {
		t.Fatalf("转换结果应为成功，实际 status=%v message=%q", resp.Status, resp.Message)
	}
	data, ok := resp.Data.(lskyUploadData)
	if !ok {
		t.Fatalf("data 类型应为 lskyUploadData，实际 %T", resp.Data)
	}
	wantURL := "https://img.example.com/uploads/2026/12/shot.webp"
	if data.Key != 42 || data.Links.URL != wantURL {
		t.Fatalf("key/url 不符：%+v", data)
	}
	if data.Links.ThumbnailURL != "https://img.example.com/uploads/2026/12/thumbnails/shot.webp" {
		t.Fatalf("thumbnail_url 未补全：%q", data.Links.ThumbnailURL)
	}
	if data.Name != "shot" || data.Extension != "webp" || data.OriginName != "shot.webp" {
		t.Fatalf("文件名拆分不符：%+v", data)
	}
	if data.Pathname != "uploads/2026/12/shot.webp" {
		t.Fatalf("pathname 不符：%q", data.Pathname)
	}
	if data.Size != 20 {
		t.Fatalf("size 应为 20KB，实际 %v", data.Size)
	}
	if data.MimeType != "image/webp" {
		t.Fatalf("mimetype 不符：%q", data.MimeType)
	}
	if data.Links.Markdown != "![shot.webp](https://img.example.com/uploads/2026/12/shot.webp)" {
		t.Fatalf("markdown 不符：%q", data.Links.Markdown)
	}
	if data.Links.DeleteURL != "" {
		t.Fatalf("delete_url 应为空：%q", data.Links.DeleteURL)
	}

	// 客户端读到的 JSON 必须包含 data.links.url（web-uploader 的 jsonPath 依赖它）。
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	links := decoded["data"].(map[string]any)["links"].(map[string]any)
	if links["url"] != wantURL {
		t.Fatalf("JSON 中 data.links.url = %v，期望 %s", links["url"], wantURL)
	}
}

func TestConvertOneImgUploadToLskyKeepsAbsoluteAndPublicDomain(t *testing.T) {
	setting := models.Settings{PublicImageDomain: "https://cdn.example.com", DefaultStorage: 7}

	resp, _ := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusOK,
		[]byte(`{"code":200,"data":{"files":[{"success":true,"id":1,"url":"/uploads/a.png","storage":"s3","filename":"a.png","file_size":1024,"mime_type":"image/png"}]}}`),
		setting, "https://img.example.com")
	data := resp.Data.(lskyUploadData)
	if data.Links.URL != "https://cdn.example.com/uploads/a.png" {
		t.Fatalf("S3 直链域名应生效，实际 %q", data.Links.URL)
	}

	resp, _ = convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusOK,
		[]byte(`{"code":200,"data":{"files":[{"success":true,"id":2,"url":"https://other.example.com/x.webp","storage":"default","filename":"x.webp","file_size":1024,"mime_type":"image/webp"}]}}`),
		models.Settings{}, "https://img.example.com")
	if got := resp.Data.(lskyUploadData).Links.URL; got != "https://other.example.com/x.webp" {
		t.Fatalf("已是绝对地址的 URL 不应改写，实际 %q", got)
	}
}

func TestConvertOneImgUploadToLskyFailures(t *testing.T) {
	setting := models.Settings{}

	t.Run("逐项失败取具体原因", func(t *testing.T) {
		body := []byte(`{"code":400,"message":"所有文件上传失败","data":{"files":[{"success":false,"file":"a.png","message":"文件超过大小限制","error_code":"file_too_large"}],"count":0,"failed_count":1}}`)
		resp, ok := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusBadRequest, body, setting, "https://img.example.com")
		if !ok || resp.Status || resp.Message != "文件超过大小限制" {
			t.Fatalf("应返回 status=false 且带上具体原因，实际 %+v", resp)
		}
		if _, isEmpty := resp.Data.(map[string]any); !isEmpty {
			t.Fatalf("失败时 data 应为空对象，实际 %T", resp.Data)
		}
	})

	t.Run("鉴权失败", func(t *testing.T) {
		body := []byte(`{"code":401,"message":"API 凭据无效、已过期或 API 未开启"}`)
		resp, ok := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusUnauthorized, body, setting, "")
		if !ok || resp.Status || resp.Message != "API 凭据无效、已过期或 API 未开启" {
			t.Fatalf("鉴权失败应转为 status=false 并保留 message，实际 %+v", resp)
		}
	})

	t.Run("限流提示", func(t *testing.T) {
		body := []byte(`{"code":429,"message":"服务器正在处理其他上传（并发上限 2），请稍后重试","data":null}`)
		resp, ok := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusTooManyRequests, body, setting, "")
		if !ok || resp.Status || !strings.Contains(resp.Message, "并发上限") {
			t.Fatalf("限流响应转换不符：%+v", resp)
		}
	})

	t.Run("非 OneImg 响应原样透传", func(t *testing.T) {
		if _, ok := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusOK, []byte(`{"hello":"world"}`), setting, ""); ok {
			t.Fatal("非 OneImg 结构不应被转换")
		}
		if _, ok := convertOneImgToLsky(http.MethodPost, "/api/v1/upload", http.StatusOK, []byte(`not-json`), setting, ""); ok {
			t.Fatal("非 JSON 响应不应被转换")
		}
	})
}

func TestConvertOneImgDeleteToLsky(t *testing.T) {
	setting := models.Settings{}

	resp, ok := convertOneImgToLsky(http.MethodDelete, "/api/v1/images/42", http.StatusOK,
		[]byte(`{"code":200,"message":"删除成功，对应存储容量已释放","data":null}`), setting, "")
	if !ok || !resp.Status || resp.Message == "" {
		t.Fatalf("删除成功应返回 status=true，实际 %+v", resp)
	}
	if _, ok := resp.Data.(map[string]any); !ok {
		t.Fatalf("删除成功 data 应为空对象，实际 %T", resp.Data)
	}

	resp, ok = convertOneImgToLsky(http.MethodDelete, "/api/v1/images/42", http.StatusNotFound,
		[]byte(`{"code":404,"message":"图片不存在","data":null}`), setting, "")
	if !ok || resp.Status || resp.Message != "图片不存在" {
		t.Fatalf("删除失败应返回 status=false + message，实际 %+v", resp)
	}
}

// TestLskyCompatMiddleware 验证响应捕获中间件确实能改写 Gin 写出的响应，
// 包括鉴权中间件提前 Abort 的情况。
func TestLskyCompatMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldApp := config.App
	config.App = &config.Config{AppURL: "https://img.example.com"}
	defer func() { config.App = oldApp }()

	r := gin.New()
	r.POST("/api/v1/upload",
		LskyCompat(),
		func(c *gin.Context) {
			if c.GetHeader("Authorization") != "Bearer oi_good" {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": 401, "message": "API 凭据无效"})
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"code":    200,
				"message": "上传成功",
				"data": gin.H{
					"count": 1,
					"files": []gin.H{{
						"success":       true,
						"id":            7,
						"url":           "/uploads/2026/12/a.webp",
						"filename":      "a.webp",
						"file_size":     4096,
						"mime_type":     "image/webp",
						"storage":       "default",
						"thumbnail_url": "/uploads/2026/12/thumbnails/a.webp",
					}},
				},
			})
		})

	t.Run("成功响应", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", nil)
		req.Header.Set("Authorization", "Bearer oi_good")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP 状态码应为 200，实际 %d", rec.Code)
		}
		var body struct {
			Status  bool   `json:"status"`
			Message string `json:"message"`
			Data    struct {
				Key   int `json:"key"`
				Links struct {
					URL string `json:"url"`
				} `json:"links"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是合法 JSON：%v，body=%s", err, rec.Body.String())
		}
		if !body.Status || body.Data.Key != 7 || body.Data.Links.URL != "https://img.example.com/uploads/2026/12/a.webp" {
			t.Fatalf("响应转换不符：%s", rec.Body.String())
		}
	})

	t.Run("鉴权失败也转为 Lsky 格式", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("Lsky 业务失败约定 HTTP 200，实际 %d", rec.Code)
		}
		var body struct {
			Status  bool           `json:"status"`
			Message string         `json:"message"`
			Data    map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是合法 JSON：%v", err)
		}
		if body.Status || body.Message != "API 凭据无效" || body.Data == nil {
			t.Fatalf("鉴权失败转换不符：%s", rec.Body.String())
		}
	})
}
