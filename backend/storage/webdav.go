package storage

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"oneimg/backend/utils/safefetch"
)

type webDAVDriver struct {
	base       *url.URL
	user, pass string
	client     *http.Client
}

func NewWebDAV(base, user, pass string, client *http.Client) (Driver, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("invalid WebDAV endpoint")
	}
	return &webDAVDriver{u, user, pass, storageHTTPClient(client)}, nil
}
func storageHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{Timeout: 30_000_000_000}
	}
	copy := *client
	// Never forward source credentials to a redirect target.
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}

// maxWebDAVRedirects 是单次读取允许跟随的重定向跳数。
// 签名直链一般一跳到底；留出余量只为容忍网关自身的区域/健康检查跳转。
const maxWebDAVRedirects = 5

// validateRedirectTarget 校验重定向目标是否落在公网。
//
// 存储端点本身在控制器层已经校验过，但 302 的 Location 是**服务器临时给出**的
// 新地址：网关可以把它指向 127.0.0.1 / 10.x / 169.254.169.254，而
// storageHTTPClient 套不上 safefetch 的 DialControl（它是共享 client），
// 这里就是重定向路径上唯一的闸。
// 抽成变量是为了让回归测试能指向本地测试服务器。
var validateRedirectTarget = func(raw string) error {
	return safefetch.ValidatePublicHTTPURL(raw)
}

// objectURL 拼出某个 key 的完整地址。
func (d *webDAVDriver) objectURL(key string) *url.URL {
	u := *d.base
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + key
	u.RawPath = ""
	return &u
}

// sameOrigin 判断目标是否仍是存储端点本身（同协议、同主机）。
//
// 跨源必须丢掉 BasicAuth：签名直链落在对象存储的域（天翼云是 *.mini189.cn），
// 把 WebDAV 的用户名口令带过去等于把凭据交给重定向目标。
// 协议也必须一致，否则 https→http 的降级跳转会把口令送进明文链路。
func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// redirectTarget 从 3xx 响应里取出下一跳地址；不是重定向则返回 nil。
func redirectTarget(resp *http.Response, base *url.URL) *url.URL {
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return nil
	}
	raw := strings.TrimSpace(resp.Header.Get("Location"))
	if raw == "" {
		return nil
	}
	next, err := base.Parse(raw)
	if err != nil || (next.Scheme != "http" && next.Scheme != "https") || next.Host == "" {
		return nil
	}
	return next
}

func (d *webDAVDriver) request(ctx context.Context, method, key string, r io.Reader, size int64, contentType string) (*http.Response, error) {
	u := d.objectURL(key)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), r)
	if err != nil {
		return nil, err
	}
	if d.user != "" {
		req.SetBasicAuth(d.user, d.pass)
	}
	if r != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, errors.New("WebDAV transport failed")
	}
	return resp, nil
}

// download 发起读取请求并跟随 3xx。
//
// 为什么必须跟随：OpenList / AList 这类网关挂上天翼云、阿里云盘、115 之后，
// GET 并不自己吐字节，而是 302 到对象存储的签名地址（天翼云即
// gdtelecom-*.mini189.cn 上带 X-Amz-Signature 的链接）。此前统一
// 「不跟随重定向」，这类存储于是恒拿到 302，被上层翻译成 502「文件获取失败」，
// 连刚上传成功的图都读不回来。
func (d *webDAVDriver) download(ctx context.Context, key string) (*http.Response, error) {
	target := d.objectURL(key)
	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, err
		}
		if d.user != "" && sameOrigin(target, d.base) {
			req.SetBasicAuth(d.user, d.pass)
		}
		resp, err := d.client.Do(req)
		if err != nil {
			return nil, errors.New("WebDAV transport failed")
		}
		next := redirectTarget(resp, target)
		if next == nil {
			return resp, nil
		}
		resp.Body.Close()
		if hop >= maxWebDAVRedirects {
			return nil, errors.New("WebDAV redirect limit exceeded")
		}
		// 同源跳转不额外校验：那个端点本来就是用户配置、控制器已校验过的地址，
		// 而自建 NAS 常见落在内网。只有跳到新主机才需要挡住内网目标。
		if !sameOrigin(next, target) {
			if err := validateRedirectTarget(next.String()); err != nil {
				return nil, errors.New("WebDAV redirect target rejected")
			}
		}
		target = next
	}
}

func httpStorageError(status int) error {
	switch status {
	case 404, 410:
		return ErrNotFound
	case 401, 403:
		return ErrAccessDenied
	default:
		return fmt.Errorf("storage HTTP status %d", status)
	}
}
func (d *webDAVDriver) Upload(ctx context.Context, ref Ref, r io.Reader, o UploadOptions) (Info, error) {
	key, err := Key(ref.Key)
	if err != nil {
		return Info{}, err
	}
	if o.Size < 0 {
		return Info{}, errors.New("unknown artifact size")
	}
	parent := path.Dir(key)
	if parent != "." {
		current := ""
		for _, part := range strings.Split(parent, "/") {
			current = path.Join(current, part)
			resp, e := d.request(ctx, "MKCOL", current, nil, 0, "")
			if e != nil {
				return Info{}, e
			}
			resp.Body.Close()
			if resp.StatusCode != 201 && resp.StatusCode != 204 && resp.StatusCode != 405 {
				return Info{}, httpStorageError(resp.StatusCode)
			}
		}
	}
	resp, err := d.request(ctx, http.MethodPut, key, r, o.Size, o.ContentType)
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 204 {
		return Info{}, httpStorageError(resp.StatusCode)
	}
	return Info{Size: o.Size, ContentType: o.ContentType}, nil
}
func (d *webDAVDriver) Get(ctx context.Context, ref Ref) (io.ReadCloser, error) {
	key, err := Key(ref.Key)
	if err != nil {
		return nil, err
	}
	resp, err := d.download(ctx, key)
	if err != nil {
		return nil, err
	}
	// 206 一并放行：网关可能对 Range 直接回片段而不是整份 200。
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return nil, httpStorageError(resp.StatusCode)
	}
	return resp.Body, nil
}

// davMultistatus 只解析 Stat 需要的几个属性，够用即可，
// 不引入完整的 WebDAV 解析器。
type davMultistatus struct {
	Responses []struct {
		Propstat []struct {
			Status string `xml:"status"`
			Prop   struct {
				ContentLength string `xml:"getcontentlength"`
				ContentType   string `xml:"getcontenttype"`
				LastModified  string `xml:"getlastmodified"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

// Stat 用 PROPFIND Depth:0 取元信息。
//
// 不用 HEAD 的原因：网盘网关的 HEAD 与 GET 一样会被 302 到签名直链，
// 而签名直链只给字节不给 HEAD（实测天翼云直接 403），于是 Stat 恒失败。
// PROPFIND 走的是 WebDAV 自己的元数据接口，网关会老老实实回
// getcontentlength / getcontenttype，也顺带拿到 Last-Modified。
func (d *webDAVDriver) Stat(ctx context.Context, ref Ref) (Info, error) {
	key, err := Key(ref.Key)
	if err != nil {
		return Info{}, err
	}
	info, status, err := d.propfind(ctx, key)
	if err != nil {
		return Info{}, err
	}
	switch status {
	case http.StatusOK, http.StatusMultiStatus:
		return info, nil
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		// 少数轻量 dav 实现不认 PROPFIND，退回 HEAD。
		return d.headStat(ctx, key)
	}
	return Info{}, httpStorageError(status)
}

func (d *webDAVDriver) propfind(ctx context.Context, key string) (Info, int, error) {
	u := d.objectURL(key)
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", u.String(), nil)
	if err != nil {
		return Info{}, 0, err
	}
	if d.user != "" {
		req.SetBasicAuth(d.user, d.pass)
	}
	req.Header.Set("Depth", "0")
	resp, err := d.client.Do(req)
	if err != nil {
		return Info{}, 0, errors.New("WebDAV transport failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusMultiStatus {
		return Info{}, resp.StatusCode, nil
	}

	// 元信息最多几百字节，1MiB 上限防的是被异常网关塞满内存。
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Info{}, 0, errors.New("WebDAV transport failed")
	}
	var multistatus davMultistatus
	if err := xml.Unmarshal(body, &multistatus); err != nil {
		return Info{}, 0, errors.New("invalid WebDAV propfind response")
	}

	var info Info
	found := false
	for _, resource := range multistatus.Responses {
		for _, propstat := range resource.Propstat {
			if propstat.Status != "" && !strings.Contains(propstat.Status, " 200 ") {
				continue
			}
			info = Info{}
			if size, parseErr := strconv.ParseInt(strings.TrimSpace(propstat.Prop.ContentLength), 10, 64); parseErr == nil {
				info.Size = size
			}
			info.ContentType = strings.TrimSpace(propstat.Prop.ContentType)
			if modified, parseErr := http.ParseTime(strings.TrimSpace(propstat.Prop.LastModified)); parseErr == nil {
				info.Modified = modified
			}
			found = true
			break
		}
		if found {
			break
		}
	}
	if !found {
		// 207 但没有可用的 propstat：多半是路径不存在，网关却回了空 multistatus。
		return Info{}, http.StatusNotFound, nil
	}
	return info, http.StatusOK, nil
}

func (d *webDAVDriver) headStat(ctx context.Context, key string) (Info, error) {
	resp, err := d.request(ctx, http.MethodHead, key, nil, 0, "")
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Info{}, httpStorageError(resp.StatusCode)
	}
	size, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return Info{Size: size, ContentType: resp.Header.Get("Content-Type"), Modified: modified}, nil
}

func (d *webDAVDriver) Delete(ctx context.Context, ref Ref) error {
	key, err := Key(ref.Key)
	if err != nil {
		return err
	}
	resp, err := d.request(ctx, http.MethodDelete, key, nil, 0, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 200 || resp.StatusCode == 204 {
		return nil
	}
	return httpStorageError(resp.StatusCode)
}
