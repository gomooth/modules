package config

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gomooth/xerror"
)

// RemoteOptions 远程配置源的启动期选项（旗标原值由调用方解析后传入）。
type RemoteOptions struct {
	AllowHTTP bool   // 显式放行明文 http（缺省仅 https）
	PubKey    string // ed25519 公钥文件路径；空 = 不验签（告警）
}

// Remote 远程配置源：配置 URL、签名 URL、本地落盘路径、自建 HTTP 客户端、
// 验签公钥（nil = 不验签）与条件请求状态（ETag / Last-Modified：首拉不带，
// 仅在本地确认与服务端一致后推进）。Pull 并发安全：内部串行化——轮询器与
// SIGHUP 手动触发可能同时拉取同一实例，条件请求状态只在串行内读写。
// 停机时调用 Close 释放空闲连接。
type Remote struct {
	url    string
	sigURL string // <配置 URL>.sig，.sig 插在查询串之前
	local  string
	client *http.Client
	pub    ed25519.PublicKey

	mu           sync.Mutex // 串行化 Pull（同时只允许一次拉取在途）
	etag         string
	lastModified string
}

const (
	// remoteHTTPTimeout 单次拉取（含重定向链）的总超时。
	remoteHTTPTimeout = 10 * time.Second
	// remoteMaxRedirects 重定向上限。
	remoteMaxRedirects = 10

	// maxRemoteConfigBytes 远程配置响应体上限：配置文件远小于此，与
	// [server].max_body_bytes 缺省（10 MiB）同量级；不设上限时失控的服务端
	// 可让进程无限吃内存。
	maxRemoteConfigBytes int64 = 10 << 20
	// maxRemoteSignatureBytes 签名文件响应体上限：64 字节签名的 base64 为
	// 88 字符，留余量给换行与空白。
	maxRemoteSignatureBytes int64 = 4 << 10
)

// newRemoteHTTPClient 远程源专用客户端：10 秒超时；重定向至多 10 跳，且拒绝
// https→http 降级——返回 ErrUseLastResponse 让 3xx 原样回到调用方、由 Pull
// 判定报错（不跟随）。降级判定看每一跳的前一请求而非仅链首：http 起步、经
// https 再回 http 的链同样拦下。自建而不复用 fsutil.Download：客户端随远程
// 源长存（连接复用、可单独关闭空闲连接），且需按条件头构造请求。Transport
// 克隆自 http.DefaultTransport（保留环境代理设置）并独占一份，空闲连接归本
// 客户端所有、关闭时不波及全局缺省传输。
func newRemoteHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   remoteHTTPTimeout,
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= remoteMaxRedirects {
				return xerror.Errorf("stopped after %d redirects", remoteMaxRedirects)
			}
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// NewRemote 构造远程配置源。传输安全：缺省仅 https，http 须 AllowHTTP 显式
// 放行（放行后仍告警——明文链路上的配置与签名可被整体替换）。验签：
// PubKey 非空则加载 ed25519 公钥（PEM 或 base64 裸 32 字节）；为空则不验签
// 并告警。返回告警供调用方在日志器就位后输出；报错时不返回告警。
func NewRemote(rawURL, localPath string, opts RemoteOptions) (*Remote, []Warning, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, xerror.Wrapf(err, "远程配置 URL 非法（%s）", sanitizedURL(rawURL))
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, xerror.Errorf("远程配置 URL 非法（%s）：须为带主机的 http/https 地址", sanitizedURL(rawURL))
	}

	var warnings []Warning
	if u.Scheme == "http" {
		if !opts.AllowHTTP {
			return nil, nil, xerror.Errorf("远程配置仅支持 https（%s）；确需 http 请加 -conf-allow-http 旗标显式放行", sanitizedURL(rawURL))
		}
		warnings = append(warnings, Warning{Message: "remote config over plain http (allowed by -conf-allow-http)", Keys: []string{sanitizedURL(rawURL)}})
	}

	// 签名地址 = 配置地址的路径加 .sig，查询串原样保留（签名 URL 常靠查询串
	// 带令牌；简单拼接会把 .sig 接到查询串末尾、路径不变）
	u.Path += ".sig"

	r := &Remote{
		url:    rawURL,
		sigURL: u.String(),
		local:  localPath,
		client: newRemoteHTTPClient(),
	}
	if opts.PubKey != "" {
		pub, err := loadPublicKey(opts.PubKey)
		if err != nil {
			return nil, nil, err
		}
		r.pub = pub
	} else {
		warnings = append(warnings, Warning{Message: "remote config signature verification disabled (no -conf-pubkey)", Keys: []string{sanitizedURL(rawURL)}})
	}
	return r, warnings, nil
}

// Pull 拉取远程配置并报告本地是否已变更：条件请求（首拉无缓存头，之后带
// If-None-Match / If-Modified-Since）→ 304 即未变更 → 200 时与本地落盘
// 字节相同即未变更 → 有公钥则拉 .sig 验签 → 原子落盘 → 已变更。错误文案
// 点名脱敏地址（scheme://host/path，查询串不进文案——签名 URL 常靠查询串
// 带令牌）与原因；任何错误都不触碰本地文件。并发调用在同一实例上串行执行
// （后到者等先到者完成），条件请求状态不会读到半程。
func (r *Remote) Pull(ctx context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.rawURL(), nil)
	if err != nil {
		return false, xerror.Wrapf(err, "构造远程配置请求失败（%s）", r.URL())
	}
	conditional := false
	if r.etag != "" {
		req.Header.Set("If-None-Match", r.etag)
		conditional = true
	}
	if r.lastModified != "" {
		req.Header.Set("If-Modified-Since", r.lastModified)
		conditional = true
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return false, xerror.Wrapf(err, "拉取远程配置失败（%s）", r.URL())
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusNotModified:
		if !conditional {
			// 无条件请求不可能「未修改」：服务端语义异常。按未变更处理会让
			// 落盘文件缺席、错误延后到解析文件时才以「文件不存在」暴露
			return false, xerror.Errorf("拉取远程配置失败（%s）：服务端对无条件请求返回 304", r.URL())
		}
		return false, nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		discardBody(resp)
		return false, xerror.Errorf("拉取远程配置失败（%s）：HTTP %d redirect 未被跟随（拒绝 https→http 降级，或响应缺少 Location），Location=%q",
			r.URL(), resp.StatusCode, resp.Header.Get("Location"))
	case resp.StatusCode != http.StatusOK:
		discardBody(resp)
		return false, xerror.Errorf("拉取远程配置失败（%s）：HTTP %d", r.URL(), resp.StatusCode)
	}

	content, err := readBody(resp, maxRemoteConfigBytes, "内容", r.URL())
	if err != nil {
		return false, err
	}

	if current, err := os.ReadFile(r.local); err == nil && bytes.Equal(current, content) {
		r.rememberValidators(resp)
		return false, nil
	}
	if r.pub != nil {
		if err := r.fetchSignature(ctx, content); err != nil {
			return false, err
		}
	}
	if err := writeAtomic(r.local, content); err != nil {
		return false, err
	}
	r.rememberValidators(resp)
	return true, nil
}

// Close 释放远程源持有的空闲连接（Transport 独占一份，不随全局缺省传输
// 回收）：运行期拉取器停机时调用。不调用只是让空闲 TLS 连接挂到
// IdleConnTimeout 才断，不泄漏。
func (r *Remote) Close() {
	r.client.CloseIdleConnections()
}

// URL 远程配置源的脱敏地址（scheme://host/path，去查询串与 userinfo）供日志
// 与错误文案定位：签名 URL 常靠查询串带令牌，完整地址进日志会把令牌泄进
// 日志系统；实际请求一律走 rawURL。
func (r *Remote) URL() string {
	return sanitizedURL(r.url)
}

// rawURL 完整配置地址（含查询串）：仅供实际请求使用，不进日志与错误文案。
func (r *Remote) rawURL() string {
	return r.url
}

// sanitizedURL 日志与错误文案用的脱敏地址：scheme://host/path——查询串与
// userinfo（含令牌、口令的常见携带位）不出现在日志里，路径保留以便定位。
// 无法解析或无主机的输入原样返回：该地址在构造期即被拒绝、不会被请求，原样
// 带回便于修正命令行输入。
func sanitizedURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

// rememberValidators 记录条件请求验证器；服务端未给的头即清空，下次退回
// 无条件请求。只在本地确认与服务端一致（字节相同或落盘成功）之后调用：
// 验签失败与落盘失败都保持上次成功拉取的值——若推进到失败响应的验证器，
// 下次条件请求会被远端回 304 当作未变更，坏内容既未落盘也不会再被重试。
func (r *Remote) rememberValidators(resp *http.Response) {
	r.etag = resp.Header.Get("ETag")
	r.lastModified = resp.Header.Get("Last-Modified")
}

// fetchSignature 拉取签名 URL 并验签：签名文件为 base64 标准编码的 64 字节
// ed25519 签名（容忍折行与任意 ASCII 空白），验签对象为配置原始字节。非 200、
// 超限与验签失败都报错，文案点名脱敏的签名地址；不落盘由调用方保证。
func (r *Remote) fetchSignature(ctx context.Context, content []byte) error {
	sigDisplay := sanitizedURL(r.sigURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.sigURL, nil)
	if err != nil {
		return xerror.Wrapf(err, "构造远程配置签名请求失败（%s）", sigDisplay)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return xerror.Wrapf(err, "拉取远程配置签名失败（%s）", sigDisplay)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		discardBody(resp)
		return xerror.Errorf("拉取远程配置签名失败（%s）：HTTP %d——签名文件缺失或不可达，拒绝落盘未验签的配置", sigDisplay, resp.StatusCode)
	}

	raw, err := readBody(resp, maxRemoteSignatureBytes, "签名文件", sigDisplay)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(stripAllASCIIWhitespace(string(raw)))
	if err != nil {
		return xerror.Wrapf(err, "远程配置签名文件（%s）不是 base64 标准编码", sigDisplay)
	}
	if err := verifySignature(content, sig, r.pub); err != nil {
		return xerror.Wrapf(err, "远程配置签名校验失败（%s）", sigDisplay)
	}
	return nil
}

// readBody 读取响应体并施加上限：多读一个字节判断超限，超限报错含「过大」
// 与上限并点名地址（displayURL 为调用方给出的脱敏形态；what 为「内容」或
// 「签名文件」，拼进文案定位）。
func readBody(resp *http.Response, limit int64, what, displayURL string) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, xerror.Wrapf(err, "读取远程配置%s响应失败（%s）", what, displayURL)
	}
	if int64(len(content)) > limit {
		return nil, xerror.Errorf("远程配置%s过大：超过 %s 上限（%s）", what, humanBytes(limit), displayURL)
	}
	return content, nil
}

// humanBytes 上限的可读形态（10 MiB / 4 KiB），用于报错文案。
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	default:
		return fmt.Sprintf("%d 字节", n)
	}
}

// loadPublicKey 读取并解析 ed25519 公钥文件：PEM（PKIX 格式，类型须为
// PUBLIC KEY）或 base64 标准编码的 32 字节裸公钥；base64 路径容忍折行与
// 任意 ASCII 空白（编辑器、echo 重定向的常见产物），PEM 交给 pem.Decode
// 自带的空白容错。
func loadPublicKey(path string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, xerror.Wrapf(err, "读取远程配置签名公钥文件失败（%s）", path)
	}
	if block, _ := pem.Decode(raw); block != nil {
		if block.Type != "PUBLIC KEY" {
			return nil, xerror.Errorf("远程配置签名公钥文件（%s）的 PEM 类型为 %q（须为 PUBLIC KEY）", path, block.Type)
		}
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, xerror.Wrapf(err, "远程配置签名公钥文件（%s）的 PEM 内容无法解析（须为 PKIX 格式的 ed25519 公钥）", path)
		}
		pub, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, xerror.Errorf("远程配置签名公钥文件（%s）不是 ed25519 公钥（实际 %T；仅支持 ed25519）", path, key)
		}
		return pub, nil
	}

	decoded, err := base64.StdEncoding.DecodeString(stripAllASCIIWhitespace(string(raw)))
	if err != nil {
		return nil, xerror.Wrapf(err, "远程配置签名公钥文件（%s）既非 PEM 也非 base64 标准编码的裸公钥", path)
	}
	if len(decoded) != ed25519.PublicKeySize {
		return nil, xerror.Errorf("远程配置签名公钥文件（%s）解码后为 %d 字节（ed25519 公钥须为 %d 字节）", path, len(decoded), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(decoded), nil
}

// stripAllASCIIWhitespace 移除字符串中的全部 ASCII 空白（空格、Tab 与各类
// 换行）：签名与公钥文件里的空白纯属传输与编辑产物——GNU coreutils 的
// base64 缺省按 76 列折行输出（Linux 签发机产出的 .sig 内嵌换行是常态），
// 手工编辑又常引入空格与 Tab；Go 的 base64 解码器只跳过 \n 与 \r，其余
// 空白直接报非法编码，解码前统一剥净。PEM 不经此处理：pem.Decode 自带
// 空白容错，且 PEM 帧结构本身依赖换行。
func stripAllASCIIWhitespace(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			return -1
		}
		return r
	}, s)
}

// verifySignature ed25519 验签：签名须为 64 字节原始签名，验签对象为配置
// 原始字节（不做任何规范化——等价的 TOML 写法或传输层的换行转换都会使
// 字节不同，签名只对字节负责）。
func verifySignature(content, sig []byte, pub ed25519.PublicKey) error {
	if len(sig) != ed25519.SignatureSize {
		return xerror.Errorf("签名长度 %d 字节非法（ed25519 签名须为 %d 字节）", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, content, sig) {
		return xerror.New("签名与配置内容不匹配")
	}
	return nil
}

// writeAtomic 原子落盘：写同目录临时文件（CreateTemp 缺省 0600——配置含
// 密钥，仅属主可读写）后 rename 替换，读取方任何时候看到的都是完整的旧
// 文件或完整的新文件；任一步失败都清理临时文件、不触碰既有文件。
func writeAtomic(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return xerror.Wrapf(err, "创建远程配置落盘目录失败（%s）", dir)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return xerror.Wrapf(err, "创建远程配置临时文件失败（%s）", dir)
	}
	tmpPath := tmp.Name()
	keep := false // rename 成功后置真——关闭失败清理路径不再删除已就位文件
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(content); err != nil {
		return xerror.Wrapf(err, "写入远程配置临时文件失败（%s）", tmpPath)
	}
	if err := tmp.Sync(); err != nil {
		return xerror.Wrapf(err, "刷写远程配置临时文件失败（%s）", tmpPath)
	}
	if err := tmp.Close(); err != nil {
		return xerror.Wrapf(err, "关闭远程配置临时文件失败（%s）", tmpPath)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return xerror.Wrapf(err, "原子替换远程配置落盘文件失败（%s）", path)
	}
	keep = true
	return nil
}

// discardBody 排空响应体以允许连接复用。
func discardBody(resp *http.Response) {
	_, _ = io.Copy(io.Discard, resp.Body)
}
