package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// allowTestRedirects 放行本地回环地址的重定向目标。
// 生产逻辑要求重定向落在公网（防 SSRF），但测试服务器只能监听 127.0.0.1。
func allowTestRedirects(t *testing.T) {
	t.Helper()
	original := validateRedirectTarget
	validateRedirectTarget = func(string) error { return nil }
	t.Cleanup(func() { validateRedirectTarget = original })
}

func newTestWebDAV(t *testing.T, base string) Driver {
	t.Helper()
	driver, err := NewWebDAV(base, "onexru", "secret", nil)
	if err != nil {
		t.Fatalf("NewWebDAV(%q) 失败: %v", base, err)
	}
	return driver
}

// TestWebDAVGetFollowsGatewayRedirect 是本次故障的回归测试。
//
// OpenList 挂载天翼云后，GET 回的是 302 + 对象存储签名直链；驱动若不跟随，
// 上层只能看到 302 并回 502「文件获取失败」。同时必须确认跳转到别的域时
// 不再附 BasicAuth —— 签名直链属于第三方对象存储。
func TestWebDAVGetFollowsGatewayRedirect(t *testing.T) {
	allowTestRedirects(t)
	payload := []byte("webp-bytes-from-object-storage")

	var objectAuth string
	object := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		objectAuth = r.Header.Get("Authorization")
		_, _ = w.Write(payload)
	}))
	defer object.Close()

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("预期 GET，实际 %s", r.Method)
		}
		http.Redirect(w, r, object.URL+"/PERSONCLOUD/abc.webp?X-Amz-Signature=deadbeef", http.StatusFound)
	}))
	defer gateway.Close()

	driver := newTestWebDAV(t, gateway.URL+"/dav/OneCN")
	body, err := driver.Get(context.Background(), Ref{Key: "uploads/2026/12/a.webp"})
	if err != nil {
		t.Fatalf("Get 应跟随 302，实际报错: %v", err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("读取响应体失败: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("响应体不一致: %q", got)
	}
	if objectAuth != "" {
		t.Fatalf("跨域重定向不允许携带 WebDAV 凭据，实际带了 %q", objectAuth)
	}
}

// TestWebDAVGetKeepsAuthOnSameOriginRedirect 反过来确认同源跳转仍带认证：
// 网关把 /dav/OneCN/x 跳到 /dav/OneCN/x?download=1 这类同域地址很常见。
func TestWebDAVGetKeepsAuthOnSameOriginRedirect(t *testing.T) {
	allowTestRedirects(t)
	var seen []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		if len(seen) == 1 {
			http.Redirect(w, r, server.URL+"/dav/OneCN/download/a.webp", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	driver := newTestWebDAV(t, server.URL+"/dav/OneCN")
	body, err := driver.Get(context.Background(), Ref{Key: "uploads/a.webp"})
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	body.Close()
	if len(seen) != 2 {
		t.Fatalf("预期两次请求，实际 %d 次", len(seen))
	}
	for i, auth := range seen {
		if !strings.HasPrefix(auth, "Basic ") {
			t.Fatalf("第 %d 次请求缺少 BasicAuth: %q", i+1, auth)
		}
	}
}

// TestWebDAVGetRejectsPrivateRedirect 确认重定向目标仍受内网拦截约束，
// 否则任何被挂上的 WebDAV 都能把服务端引向 127.0.0.1 / 云 metadata。
func TestWebDAVGetRejectsPrivateRedirect(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/secret", http.StatusFound)
	}))
	defer gateway.Close()

	driver := newTestWebDAV(t, gateway.URL+"/dav/OneCN")
	if _, err := driver.Get(context.Background(), Ref{Key: "uploads/a.webp"}); err == nil {
		t.Fatal("指向内网的重定向必须被拒绝")
	} else if errors.Is(err, ErrNotFound) {
		t.Fatalf("错误类型不应是 ErrNotFound: %v", err)
	}
}

func TestWebDAVGetRedirectLoopIsBounded(t *testing.T) {
	allowTestRedirects(t)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+r.URL.Path, http.StatusFound)
	}))
	defer server.Close()

	driver := newTestWebDAV(t, server.URL+"/dav/OneCN")
	if _, err := driver.Get(context.Background(), Ref{Key: "uploads/a.webp"}); err == nil {
		t.Fatal("环形重定向必须报错而不是无限请求")
	}
}

func TestWebDAVGetMapsAccessDenied(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	driver := newTestWebDAV(t, server.URL+"/dav/OneCN")
	_, err := driver.Get(context.Background(), Ref{Key: "uploads/a.webp"})
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("401 应映射为 ErrAccessDenied，实际: %v", err)
	}
}

const propfindBody = `<?xml version="1.0" encoding="UTF-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/dav/OneCN/uploads/2026/12/a.webp</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>a.webp</D:displayname>
        <D:getcontentlength>20320</D:getcontentlength>
        <D:getcontenttype>image/webp</D:getcontenttype>
        <D:getlastmodified>Tue, 08 Dec 2026 07:28:48 GMT</D:getlastmodified>
        <D:resourcetype/>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`

// TestWebDAVStatUsesPropfind：网关的 HEAD 会被 302 到签名直链，
// 而签名直链对 HEAD 直接 403，元信息只能走 PROPFIND。
func TestWebDAVStatUsesPropfind(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			t.Errorf("预期 PROPFIND，实际 %s", r.Method)
		}
		if depth := r.Header.Get("Depth"); depth != "0" {
			t.Errorf("预期 Depth: 0，实际 %q", depth)
		}
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(propfindBody))
	}))
	defer server.Close()

	driver := newTestWebDAV(t, server.URL+"/dav/OneCN")
	info, err := driver.Stat(context.Background(), Ref{Key: "uploads/2026/12/a.webp"})
	if err != nil {
		t.Fatalf("Stat 失败: %v", err)
	}
	if info.Size != 20320 {
		t.Fatalf("大小解析错误: %d", info.Size)
	}
	if info.ContentType != "image/webp" {
		t.Fatalf("类型解析错误: %q", info.ContentType)
	}
	if info.Modified.IsZero() {
		t.Fatal("修改时间未解析")
	}
}

func TestWebDAVStatNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	driver := newTestWebDAV(t, server.URL+"/dav/OneCN")
	_, err := driver.Stat(context.Background(), Ref{Key: "uploads/missing.webp"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("404 应映射为 ErrNotFound，实际: %v", err)
	}
}

// TestWebDAVStatFallsBackToHead 覆盖不支持 PROPFIND 的轻量 dav 实现。
func TestWebDAVStatFallsBackToHead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Length", "1234")
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	driver := newTestWebDAV(t, server.URL+"/dav/OneCN")
	info, err := driver.Stat(context.Background(), Ref{Key: "uploads/a.png"})
	if err != nil {
		t.Fatalf("Stat 回退 HEAD 失败: %v", err)
	}
	if info.Size != 1234 || info.ContentType != "image/png" {
		t.Fatalf("HEAD 回退取到的元信息不对: %+v", info)
	}
}

// TestWebDAVKeyMustStayValidated 防止有人为了「支持特殊文件名」放宽 Key 校验：
// 键里带 .. 或查询串会拼出端点之外的目标。
func TestWebDAVKeyMustStayValidated(t *testing.T) {
	driver := newTestWebDAV(t, "https://dav.example.com/root")
	for _, key := range []string{"../etc/passwd", "a/../../b", "a.webp?x=1", "a\\b.webp"} {
		if _, err := driver.Get(context.Background(), Ref{Key: key}); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("key %q 应被拒绝，实际: %v", key, err)
		}
	}
}
