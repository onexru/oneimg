package webdav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"oneimg/backend/utils/safefetch"
)

type Config struct {
	BaseURL  string
	Username string
	Password string
	Timeout  time.Duration
}

type WebDAVClient struct {
	config Config
}

// 创建WebDAV客户端
func Client(cfg Config) *WebDAVClient {
	// 设置超时时间
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}

	// 确保BaseURL以"/"结尾
	if cfg.BaseURL != "" && !strings.HasSuffix(cfg.BaseURL, "/") {
		cfg.BaseURL += "/"
	}
	return &WebDAVClient{config: cfg}
}

// httpClient 返回禁用重定向跟随的 HTTP 客户端：WebDAV 服务器可通过
// 3xx 把请求重定向到任意主机（含内网地址），测试连接时跟随重定向
// 既掩盖配置错误又扩大出站面。与 storage/webdav.go 的做法保持一致。
func (c *WebDAVClient) httpClient() *http.Client {
	return &http.Client{
		Timeout: c.config.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		// 连接期再校验一次目标 IP。
		// 控制器层已做过解析期校验，但 DNS rebinding 可以让域名在两次解析
		// 之间改指向内网；Control 拿到的是即将拨号的 IP，是最后一道闸。
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout: c.config.Timeout,
				Control: safefetch.DialControl,
			}).DialContext,
		},
	}
}

func (c *WebDAVClient) NormalizePath(path string) string {
	// 空路径直接返回空，避免转为.
	if path == "" || path == "." {
		return ""
	}
	// 替换所有反斜杠为正斜杠
	path = strings.ReplaceAll(path, "\\", "/")
	// 去除重复的 /
	parts := strings.Split(path, "/")
	cleanParts := []string{}
	for _, part := range parts {
		if part != "" && part != "." { // 过滤.和空字符串
			cleanParts = append(cleanParts, part)
		}
	}
	// 重新拼接为标准路径
	cleanPath := strings.Join(cleanParts, "/")
	return cleanPath
}

// WebDAVStat 检查路径是否存在
func (c *WebDAVClient) WebDAVStat(ctx context.Context, path string) (bool, error) {
	// 标准化路径
	cleanPath := c.NormalizePath(path)
	fullURL := c.config.BaseURL + cleanPath

	req, err := http.NewRequestWithContext(ctx, "PROPFIND", fullURL, nil)
	if err != nil {
		return false, fmt.Errorf("构建请求失败：%w", err)
	}

	if c.config.Username != "" && c.config.Password != "" {
		req.SetBasicAuth(c.config.Username, c.config.Password)
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("User-Agent", "OneIMG/3.0")

	client := c.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("请求失败：%w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case 207:
		return true, nil
	case 404:
		return false, nil
	case 401:
		return false, errors.New("认证失败：用户名或密码错误")
	case 403:
		return false, errors.New("权限不足：无访问该路径的权限")
	case 500:
		return false, fmt.Errorf("服务器内部错误（可能是路径格式错误）：%s", cleanPath)
	default:
		return false, fmt.Errorf("未知错误，状态码：%d", resp.StatusCode)
	}
}

// WebDAVMkdirAll 递归创建目录
func (c *WebDAVClient) WebDAVMkdirAll(ctx context.Context, dirPath string) error {
	// 标准化路径
	cleanDir := c.NormalizePath(dirPath)
	if cleanDir == "" {
		return nil
	}

	// 拆分路径为多级
	parts := strings.Split(cleanDir, "/")
	currentPath := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		// 拼接当前级路径（始终用 / 分隔）
		currentPath += part + "/"

		// 检查当前目录是否存在
		exists, err := c.WebDAVStat(ctx, currentPath)
		if err != nil {
			return fmt.Errorf("检查目录 %s 失败：%w", currentPath, err)
		}
		if exists {
			continue
		}

		// 构建 MKCOL 请求（创建目录）
		fullURL := c.config.BaseURL + currentPath
		req, err := http.NewRequestWithContext(ctx, "MKCOL", fullURL, nil)
		if err != nil {
			return fmt.Errorf("构建创建目录请求失败：%w", err)
		}
		if c.config.Username != "" && c.config.Password != "" {
			req.SetBasicAuth(c.config.Username, c.config.Password)
		}

		client := c.httpClient()
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("创建目录 %s 失败：%w", currentPath, err)
		}
		defer resp.Body.Close()

		log.Printf("创建目录 %s 响应状态码：%d", currentPath, resp.StatusCode)

		// 兼容更多状态码：201=创建成功，405=已存在，204=无内容（部分服务器返回）
		if resp.StatusCode != 201 && resp.StatusCode != 405 && resp.StatusCode != 204 {
			return fmt.Errorf("创建目录 %s 失败，状态码：%d", currentPath, resp.StatusCode)
		}
		log.Printf("目录 %s 创建成功", currentPath)
	}
	return nil
}

// WebDAVUpload 上传文件（入参为io.Reader，兼容所有流类型）
func (c *WebDAVClient) WebDAVUpload(ctx context.Context, remotePath string, file io.Reader) error {
	// 标准化远程路径
	cleanRemotePath := c.NormalizePath(remotePath)
	dirPath := filepath.Dir(cleanRemotePath)
	if dirPath == "." {
		dirPath = ""
	}

	// 创建目录
	if dirPath != "" {
		if err := c.WebDAVMkdirAll(ctx, dirPath); err != nil {
			return fmt.Errorf("创建文件目录失败：%w", err)
		}
	}

	// 读取文件内容到字节数组
	fileBytes, err := io.ReadAll(file)
	if err != nil {
		return fmt.Errorf("读取上传文件内容失败：%w", err)
	}
	fileSize := int64(len(fileBytes))
	if fileSize == 0 {
		return errors.New("上传文件内容为空")
	}

	// 构建上传URL
	fullURL := c.config.BaseURL + cleanRemotePath
	req, err := http.NewRequestWithContext(ctx, "PUT", fullURL, bytes.NewReader(fileBytes))
	if err != nil {
		return fmt.Errorf("构建上传请求失败：%w", err)
	}

	// 设置认证和请求头
	if c.config.Username != "" && c.config.Password != "" {
		req.SetBasicAuth(c.config.Username, c.config.Password)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Length", strconv.FormatInt(fileSize, 10))
	req.Header.Set("User-Agent", "OneIMG/3.0")

	client := c.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("上传失败：%w", err)
	}
	defer resp.Body.Close()

	// 读取响应体排查错误
	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		log.Printf("文件 %s 上传成功", cleanRemotePath)
		return nil
	}
	return fmt.Errorf("上传失败，状态码：%d，响应体：%s", resp.StatusCode, string(respBody))
}

// WebDAVDelete 删除文件/目录
func (c *WebDAVClient) WebDAVDelete(ctx context.Context, path string) error {
	cleanPath := c.NormalizePath(path)
	fullURL := c.config.BaseURL + cleanPath

	req, err := http.NewRequestWithContext(ctx, "DELETE", fullURL, nil)
	if err != nil {
		return fmt.Errorf("构建删除请求失败：%w", err)
	}
	if c.config.Username != "" && c.config.Password != "" {
		req.SetBasicAuth(c.config.Username, c.config.Password)
	}

	client := c.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("删除失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("删除失败，状态码：%d", resp.StatusCode)
}

// WebDAVGetFile 获取文件流。
//
// 必须跟随 3xx：OpenList / AList 挂上云盘后，GET 回的是 302 + 对象存储签名直链，
// 不跟随就只能拿到一个 302 空壳，上层会把它当成「文件获取失败」。
// 跳转到域外时不再附 BasicAuth（签名直链是第三方域，不能收 WebDAV 口令），
// 并且每跳都重新校验目标是否落在公网，避免被网关引向内网。
func (c *WebDAVClient) WebDAVGetFile(ctx context.Context, path string) (*http.Response, error) {
	cleanPath := c.NormalizePath(path)
	target := c.config.BaseURL + cleanPath
	client := c.httpClient()

	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, fmt.Errorf("构建GET请求失败：%w", err)
		}
		if c.config.Username != "" && c.config.Password != "" && sameEndpoint(target, c.config.BaseURL) {
			req.SetBasicAuth(c.config.Username, c.config.Password)
		}
		req.Header.Set("User-Agent", "OneIMG-Proxy/1.0")

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("GET请求失败：%w", err)
		}
		next, redirectErr := redirectLocation(resp, target)
		if redirectErr != nil {
			resp.Body.Close()
			return nil, redirectErr
		}
		if next == "" {
			return resp, nil
		}
		resp.Body.Close()
		if hop >= maxDownloadRedirects {
			return nil, errors.New("重定向次数过多")
		}
		target = next
	}
}

// maxDownloadRedirects 是单次下载允许跟随的重定向跳数。
const maxDownloadRedirects = 5

// redirectLocation 返回 3xx 的下一跳地址（已校验为公网 http/https）；
// 不是重定向时返回空串。
func redirectLocation(resp *http.Response, base string) (string, error) {
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return "", nil
	}
	raw := strings.TrimSpace(resp.Header.Get("Location"))
	if raw == "" {
		return "", errors.New("重定向缺少 Location")
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", errors.New("重定向目标无效")
	}
	next, err := baseURL.Parse(raw)
	if err != nil || (next.Scheme != "http" && next.Scheme != "https") || next.Host == "" {
		return "", errors.New("重定向目标无效")
	}
	// 同源跳转沿用已校验过的端点（自建 NAS 可能就在内网）；
	// 跳到新主机才要求落在公网。
	if !sameEndpoint(next.String(), base) {
		if err := validateRedirectTarget(next.String()); err != nil {
			return "", errors.New("重定向目标指向内网或保留地址")
		}
	}
	return next.String(), nil
}

// validateRedirectTarget 校验重定向目标是否落在公网。
// 抽成变量是为了让回归测试能指向本地测试服务器。
var validateRedirectTarget = func(raw string) error {
	return safefetch.ValidatePublicHTTPURL(raw)
}

// sameEndpoint 判断两处地址是否同协议同主机：只有这种重定向才允许带认证。
func sameEndpoint(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

