package config

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 远程配置源测试：httptest 服务端按路径分发主文件与 .sig，记录每个请求的
// 条件头供断言；TLS 服务端证书由用例经包内字段让客户端信任。

const remoteTestConfig = "[app]\nname = \"remote\"\n"

// remoteKeyPair 测试用 ed25519 密钥对。
type remoteKeyPair struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
}

func newRemoteKeyPair(t *testing.T) remoteKeyPair {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return remoteKeyPair{pub: pub, priv: priv}
}

func (k remoteKeyPair) sign(content []byte) []byte {
	return ed25519.Sign(k.priv, content)
}

// writePublicKeyFiles 在 dir 下写 PEM 与 base64 裸公钥两种形态的公钥文件。
func writePublicKeyFiles(t *testing.T, dir string, pub ed25519.PublicKey) (pemPath, b64Path string) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	pemPath = filepath.Join(dir, "config-pub.pem")
	require.NoError(t, os.WriteFile(pemPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600))
	b64Path = filepath.Join(dir, "config-pub.b64")
	require.NoError(t, os.WriteFile(b64Path, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o600))
	return pemPath, b64Path
}

// recordedRequest 服务端收到的一次请求：路径、查询串与条件头原值。
type recordedRequest struct {
	path            string
	query           string
	ifNoneMatch     string
	ifModifiedSince string
}

// fakeConfigServer 远程配置服务端替身：/config.toml 返回主文件内容（etag /
// lastModified 非空时输出对应响应头，且条件头命中即回 304——与真实服务端
// 的条件请求语义一致），/config.toml.sig 返回 base64 签名（sig 为 nil 时
// 404；sigBody 非空时原样输出，用于超限用例）。并发安全：handler 在服务端
// goroutine 执行，用例在客户端返回后读取；运行期改状态须经 swap。
type fakeConfigServer struct {
	content      []byte
	sig          []byte // 签名原始字节；nil = .sig 返回 404
	sigBody      []byte // 非空 = .sig 原样输出（绕过 base64 编码）
	etag         string // 空 = 不输出 ETag
	lastModified string // 空 = 不输出 Last-Modified

	mu       sync.Mutex
	requests []recordedRequest
}

// swap 在锁内替换服务端状态（模拟远端在两次拉取之间变更内容/签名/ETag）。
func (s *fakeConfigServer) swap(fn func(*fakeConfigServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func (s *fakeConfigServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, recordedRequest{
		path:            r.URL.Path,
		query:           r.URL.RawQuery,
		ifNoneMatch:     r.Header.Get("If-None-Match"),
		ifModifiedSince: r.Header.Get("If-Modified-Since"),
	})
	content, sig, sigBody, etag, lastModified := s.content, s.sig, s.sigBody, s.etag, s.lastModified
	s.mu.Unlock()

	switch r.URL.Path {
	case "/config.toml":
		if (etag != "" && r.Header.Get("If-None-Match") == etag) ||
			(lastModified != "" && r.Header.Get("If-Modified-Since") == lastModified) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		if lastModified != "" {
			w.Header().Set("Last-Modified", lastModified)
		}
		_, _ = w.Write(content)
	case "/config.toml.sig":
		switch {
		case sigBody != nil:
			_, _ = w.Write(sigBody)
		case sig == nil:
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(sig) + "\n"))
		}
	default:
		http.NotFound(w, r)
	}
}

// requestsFor 按路径过滤的请求记录（有公钥时一次拉取含主文件与 .sig 两个
// 请求，断言条件头须按路径取，不能按下标）。
func (s *fakeConfigServer) requestsFor(path string) []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []recordedRequest
	for _, req := range s.requests {
		if req.path == path {
			out = append(out, req)
		}
	}
	return out
}

func (s *fakeConfigServer) countPaths(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, req := range s.requests {
		if strings.HasPrefix(req.path, prefix) {
			n++
		}
	}
	return n
}

// newRemoteFixture 起 TLS 配置服务端替身，构造远程源并让客户端信任其证书；
// 返回远程源、本地落盘路径（独立临时目录）。
func newRemoteFixture(t *testing.T, srv *fakeConfigServer, opts RemoteOptions) (*Remote, string) {
	t.Helper()
	return newRemoteFixtureAt(t, srv, "/config.toml", opts)
}

// newRemoteFixtureAt 同 newRemoteFixture，配置 URL 取服务端地址加 pathAndQuery
// （可带查询串，用于签名地址用例）。
func newRemoteFixtureAt(t *testing.T, srv *fakeConfigServer, pathAndQuery string, opts RemoteOptions) (*Remote, string) {
	t.Helper()
	ts := httptest.NewTLSServer(srv)
	t.Cleanup(ts.Close)

	local := filepath.Join(t.TempDir(), "config.toml")
	r, _, err := NewRemote(ts.URL+pathAndQuery, local, opts)
	require.NoError(t, err)
	trustTLS(r, ts)
	return r, local
}

// trustTLS 让远程源客户端信任 httptest TLS 服务端的证书（首拉之前设置）。
func trustTLS(r *Remote, ts *httptest.Server) {
	tr := r.client.Transport.(*http.Transport)
	tr.TLSClientConfig = &tls.Config{RootCAs: x509.NewCertPool()}
	tr.TLSClientConfig.RootCAs.AddCert(ts.Certificate())
}

// setOldMtime 把文件 mtime 钉到一个久远的时间：之后若文件被重写 mtime 必然
// 变化，用于断言「未重写」（比比对写入前后纳秒级 mtime 稳定）。
func setOldMtime(t *testing.T, path string) {
	t.Helper()
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(path, old, old))
}

func assertNotRewritten(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err, "文件应仍在场")
	assert.True(t, info.ModTime().Before(time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)),
		"文件不应被重写（mtime 应保持久远值），实际 %v", info.ModTime())
}

// TestNewRemoteHTTPPolicy 传输策略：http 缺省拒绝并点名放行旗标；显式放行
// 告警；https 不因放行旗标告警；远程源无公钥告警验签关闭；非法 URL 报错。
func TestNewRemoteHTTPPolicy(t *testing.T) {
	dir := t.TempDir()
	pemPath, _ := writePublicKeyFiles(t, dir, newRemoteKeyPair(t).pub)

	cases := []struct {
		name         string
		url          string
		opts         RemoteOptions
		wantErr      string // 空 = 期望成功
		wantWarnings []string
	}{
		{
			name:    "http 未放行报错并点名旗标",
			url:     "http://cfg.example.com/config.toml",
			opts:    RemoteOptions{PubKey: pemPath},
			wantErr: "-conf-allow-http",
		},
		{
			name:         "http 显式放行告警",
			url:          "http://cfg.example.com/config.toml",
			opts:         RemoteOptions{AllowHTTP: true, PubKey: pemPath},
			wantWarnings: []string{"plain http"},
		},
		{
			name: "https 不因放行旗标告警",
			url:  "https://cfg.example.com/config.toml",
			opts: RemoteOptions{AllowHTTP: true, PubKey: pemPath},
		},
		{
			name:         "https 无公钥告警验签关闭",
			url:          "https://cfg.example.com/config.toml",
			opts:         RemoteOptions{},
			wantWarnings: []string{"signature verification disabled"},
		},
		{
			name:    "无法解析的 URL",
			url:     "://bad",
			opts:    RemoteOptions{},
			wantErr: "非法",
		},
		{
			name:    "非 http/https 协议",
			url:     "ftp://cfg.example.com/config.toml",
			opts:    RemoteOptions{},
			wantErr: "非法",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, warnings, err := NewRemote(tc.url, filepath.Join(t.TempDir(), "config.toml"), tc.opts)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Nil(t, r)
				assert.Empty(t, warnings, "报错时不返回告警")
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Contains(t, err.Error(), tc.url, "错误应点名 URL")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, r)
			assert.Len(t, warnings, len(tc.wantWarnings))
			for i, want := range tc.wantWarnings {
				assert.Contains(t, warnings[i].Message, want)
				assert.Equal(t, []string{tc.url}, warnings[i].Keys, "告警应携带 URL")
			}
		})
	}
}

// TestNewRemotePubKeyFormats 公钥文件两种形态（PEM 与 base64 裸 32 字节，
// 均允许尾随空白/换行）加载结果等价；路径不存在、内容既非 PEM 也非合法
// base64、base64 解码后长度不对、PEM 非 ed25519 公钥均报错。
func TestNewRemotePubKeyFormats(t *testing.T) {
	dir := t.TempDir()
	pemPath, b64Path := writePublicKeyFiles(t, dir, newRemoteKeyPair(t).pub)

	local := filepath.Join(dir, "config.toml")
	rPEM, _, err := NewRemote("https://cfg.example.com/config.toml", local, RemoteOptions{PubKey: pemPath})
	require.NoError(t, err)
	rB64, _, err := NewRemote("https://cfg.example.com/config.toml", local, RemoteOptions{PubKey: b64Path})
	require.NoError(t, err)
	assert.Equal(t, []byte(rPEM.pub), []byte(rB64.pub), "PEM 与 base64 裸公钥应加载为同一把公钥")
	assert.Len(t, []byte(rPEM.pub), ed25519.PublicKeySize)

	badPath := filepath.Join(dir, "not-a-key")
	require.NoError(t, os.WriteFile(badPath, []byte("this is not a key !!!"), 0o600))
	shortPath := filepath.Join(dir, "short-key")
	require.NoError(t, os.WriteFile(shortPath, []byte(base64.StdEncoding.EncodeToString([]byte("only 16 bytes!!"))+"\n"), 0o600))
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	rsaDER, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	require.NoError(t, err)
	rsaPath := filepath.Join(dir, "rsa-pub.pem")
	require.NoError(t, os.WriteFile(rsaPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rsaDER}), 0o600))

	for name, path := range map[string]string{
		"路径不存在":            filepath.Join(dir, "no-such-key"),
		"既非 PEM 也非 base64": badPath,
		"base64 长度不对":      shortPath,
		"PEM 非 ed25519":    rsaPath,
	} {
		t.Run(name, func(t *testing.T) {
			r, warnings, err := NewRemote("https://cfg.example.com/config.toml", local, RemoteOptions{PubKey: path})
			require.Error(t, err)
			assert.Nil(t, r)
			assert.Empty(t, warnings)
			assert.Contains(t, err.Error(), "公钥")
			assert.Contains(t, err.Error(), path, "错误应点名公钥文件路径")
		})
	}
}

// TestPullFirstFetchWritesAndVerifies 首拉：无公钥直接落盘；有公钥须 .sig
// 验签通过才落盘；.sig 缺失或与内容不匹配均报错且不落盘。
func TestPullFirstFetchWritesAndVerifies(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)

	t.Run("无公钥：首拉落盘不拉签名", func(t *testing.T) {
		srv := &fakeConfigServer{content: []byte(remoteTestConfig)}
		r, local := newRemoteFixture(t, srv, RemoteOptions{})

		changed, err := r.Pull(context.Background())

		require.NoError(t, err)
		assert.True(t, changed, "首拉应报告变更")
		got, err := os.ReadFile(local)
		require.NoError(t, err)
		assert.Equal(t, remoteTestConfig, string(got), "落盘内容应等于服务端内容")
		info, err := os.Stat(local)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "配置含密钥，落盘仅属主可读写")
		entries, err := os.ReadDir(filepath.Dir(local))
		require.NoError(t, err)
		assert.Len(t, entries, 1, "原子写不得残留临时文件")
		assert.Zero(t, srv.countPaths("/config.toml.sig"), "无公钥不应拉签名")
	})

	t.Run("有公钥且签名正确：验签后落盘", func(t *testing.T) {
		srv := &fakeConfigServer{content: []byte(remoteTestConfig), sig: key.sign([]byte(remoteTestConfig))}
		r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

		changed, err := r.Pull(context.Background())

		require.NoError(t, err)
		assert.True(t, changed)
		got, err := os.ReadFile(local)
		require.NoError(t, err)
		assert.Equal(t, remoteTestConfig, string(got))
		assert.Equal(t, 1, srv.countPaths("/config.toml.sig"))
	})

	t.Run("签名文件 404", func(t *testing.T) {
		srv := &fakeConfigServer{content: []byte(remoteTestConfig)}
		r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

		changed, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.False(t, changed)
		assert.Contains(t, err.Error(), "签名")
		assert.Contains(t, err.Error(), r.url+".sig", "错误应点名签名 URL")
		_, statErr := os.Stat(local)
		assert.True(t, os.IsNotExist(statErr), "验签失败不得落盘")
	})

	t.Run("签名与内容不匹配", func(t *testing.T) {
		srv := &fakeConfigServer{content: []byte(remoteTestConfig), sig: key.sign([]byte("other content"))}
		r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

		changed, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.False(t, changed)
		assert.Contains(t, err.Error(), "签名")
		_, statErr := os.Stat(local)
		assert.True(t, os.IsNotExist(statErr), "验签失败不得落盘")
	})
}

// TestPullConditionalNotModified 条件请求：首拉不带条件头；响应带 ETag
// 或 Last-Modified 时后续拉取带 If-None-Match / If-Modified-Since，服务端
// 回 304 即报告未变更且不重写文件。
func TestPullConditionalNotModified(t *testing.T) {
	cases := []struct {
		name         string
		etag         string
		lastModified string
	}{
		{"ETag", `"v1"`, ""},
		{"Last-Modified", "", "Wed, 17 Dec 2026 08:00:00 GMT"},
	}
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &fakeConfigServer{
				content:      []byte(remoteTestConfig),
				sig:          key.sign([]byte(remoteTestConfig)),
				etag:         tc.etag,
				lastModified: tc.lastModified,
			}
			r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

			changed, err := r.Pull(context.Background())
			require.NoError(t, err)
			require.True(t, changed)
			setOldMtime(t, local)

			changed, err = r.Pull(context.Background())

			require.NoError(t, err)
			assert.False(t, changed, "304 应报告未变更")
			pulls := srv.requestsFor("/config.toml")
			require.Len(t, pulls, 2)
			assert.Empty(t, pulls[0].ifNoneMatch, "首拉不应带 If-None-Match")
			assert.Empty(t, pulls[0].ifModifiedSince, "首拉不应带 If-Modified-Since")
			assert.Equal(t, tc.etag, pulls[1].ifNoneMatch, "第二次请求应回传首拉 ETag")
			assert.Equal(t, tc.lastModified, pulls[1].ifModifiedSince, "第二次请求应回传首拉 Last-Modified")
			assertNotRewritten(t, local)
		})
	}
}

// TestPullSameContentNoWrite 服务端不支持条件请求（无 ETag / Last-Modified）
// 且每次 200 返回相同内容：第二次与本地字节相同即报告未变更、不重写、不
// 再拉签名。
func TestPullSameContentNoWrite(t *testing.T) {
	key := newRemoteKeyPair(t)
	srv := &fakeConfigServer{content: []byte(remoteTestConfig), sig: key.sign([]byte(remoteTestConfig))}
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
	r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

	changed, err := r.Pull(context.Background())
	require.NoError(t, err)
	require.True(t, changed)
	setOldMtime(t, local)

	changed, err = r.Pull(context.Background())

	require.NoError(t, err)
	assert.False(t, changed, "内容与本地相同应报告未变更")
	assertNotRewritten(t, local)
	assert.Equal(t, 1, srv.countPaths("/config.toml.sig"), "内容未变不应再拉签名")
}

// TestFetchRejectsDowngradeRedirect https 源 302 到 http 地址：重定向不被
// 跟随（拒绝 https→http 降级），报错含 redirect，目标不被请求、不落盘。
func TestFetchRejectsDowngradeRedirect(t *testing.T) {
	var hits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte("downgraded"))
	}))
	t.Cleanup(target.Close)

	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/config.toml", http.StatusFound)
	}))
	t.Cleanup(ts.Close)

	local := filepath.Join(t.TempDir(), "config.toml")
	r, _, err := NewRemote(ts.URL+"/config.toml", local, RemoteOptions{})
	require.NoError(t, err)
	trustTLS(r, ts)

	changed, err := r.Pull(context.Background())

	require.Error(t, err)
	assert.False(t, changed)
	assert.Contains(t, err.Error(), "redirect")
	assert.Contains(t, err.Error(), r.url, "错误应点名配置 URL")
	assert.Zero(t, hits, "降级目标不得被请求")
	_, statErr := os.Stat(local)
	assert.True(t, os.IsNotExist(statErr), "拒绝重定向时不得落盘")
}

// TestPullNonOKStatusFails 非 200 响应：5xx 报错点名 URL 与状态码、不落盘；
// 对无条件请求回 304 属服务端异常，同样报错而非静默报告未变更（否则
// 落盘文件缺席、错误要到解析文件时才以「文件不存在」暴露、与远程源失联）。
func TestPullNonOKStatusFails(t *testing.T) {
	t.Run("HTTP 500", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		t.Cleanup(ts.Close)
		local := filepath.Join(t.TempDir(), "config.toml")
		r, _, err := NewRemote(ts.URL+"/config.toml", local, RemoteOptions{})
		require.NoError(t, err)
		trustTLS(r, ts)

		changed, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.False(t, changed)
		assert.Contains(t, err.Error(), "500")
		assert.Contains(t, err.Error(), r.url)
		_, statErr := os.Stat(local)
		assert.True(t, os.IsNotExist(statErr))
	})

	t.Run("无条件请求回 304", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotModified)
		}))
		t.Cleanup(ts.Close)
		local := filepath.Join(t.TempDir(), "config.toml")
		r, _, err := NewRemote(ts.URL+"/config.toml", local, RemoteOptions{})
		require.NoError(t, err)
		trustTLS(r, ts)

		changed, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.False(t, changed)
		assert.Contains(t, err.Error(), "304")
		assert.Contains(t, err.Error(), r.url)
	})
}

// TestPullErrorOmitsQuerySecret 查询串令牌不进错误文案与日志：签名 URL 常靠
// 查询串带令牌，报错与日志点名地址一律走脱敏形态（scheme://host/path——路径
// 可定位、令牌不泄）；实际请求仍走完整地址（查询串原样到达服务端，见
// TestPullSignatureURLKeepsQuery）。主文件与签名文件两条报错路径都钉住。
func TestPullErrorOmitsQuerySecret(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)

	t.Run("拉取失败", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		t.Cleanup(ts.Close)
		local := filepath.Join(t.TempDir(), "config.toml")
		r, _, err := NewRemote(ts.URL+"/config.toml?token=secret", local, RemoteOptions{})
		require.NoError(t, err)
		trustTLS(r, ts)

		_, err = r.Pull(context.Background())

		require.Error(t, err)
		assert.Contains(t, err.Error(), "/config.toml", "错误文案应含路径便于定位")
		assert.NotContains(t, err.Error(), "secret", "错误文案不得携带查询串里的令牌")
		assert.NotContains(t, r.URL(), "secret", "URL() 应回脱敏地址供日志使用")
	})

	t.Run("签名文件缺失", func(t *testing.T) {
		srv := &fakeConfigServer{content: []byte(remoteTestConfig)}
		r, _ := newRemoteFixtureAt(t, srv, "/config.toml?token=secret", RemoteOptions{PubKey: pemPath})

		_, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.Contains(t, err.Error(), "/config.toml.sig", "错误文案应含签名路径便于定位")
		assert.NotContains(t, err.Error(), "secret", "签名报错文案不得携带查询串里的令牌")
	})
}

// TestGetConfigFilenameHTTPPolicy 远程 http URL 经 GetConfigFilename 的传输
// 策略：未放行报错点名旗标且不落盘；显式放行落盘到 storage/config/config.toml、
// 返回远程源实例、明文 http 告警恰一次。
func TestGetConfigFilenameHTTPPolicy(t *testing.T) {
	t.Chdir(t.TempDir())
	srv := &fakeConfigServer{content: []byte(remoteTestConfig)}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	local, remote, warnings, err := GetConfigFilename(ts.URL+"/config.toml", RemoteOptions{})
	require.Error(t, err)
	assert.Nil(t, remote)
	assert.Empty(t, local)
	assert.Empty(t, warnings)
	assert.Contains(t, err.Error(), "-conf-allow-http")
	_, statErr := os.Stat(filepath.Join("storage", "config", "config.toml"))
	assert.True(t, os.IsNotExist(statErr), "拒绝时不得落盘")

	local, remote, warnings, err = GetConfigFilename(ts.URL+"/config.toml", RemoteOptions{AllowHTTP: true})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("storage", "config", "config.toml"), local, "远程配置落盘到缺省路径")
	require.NotNil(t, remote, "远程 URL 应返回远程源实例")
	got, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, remoteTestConfig, string(got))

	httpWarnings := 0
	for _, w := range warnings {
		if strings.Contains(w.Message, "plain http") {
			httpWarnings++
		}
	}
	assert.Equal(t, 1, httpWarnings, "明文 http 告警应恰一次")
	assert.Contains(t, warningsMessage(warnings), "signature verification disabled", "未给公钥应告警验签关闭")
}

func warningsMessage(warnings []Warning) string {
	var sb strings.Builder
	for _, w := range warnings {
		sb.WriteString(w.Message)
		sb.WriteString("\n")
	}
	return sb.String()
}

// TestGetConfigFilenameLocalPubKeyIgnored 本地显式路径带公钥：公钥不参与
// （本地文件不经传输、无签名可验），返回 remote=nil 并告警忽略公钥；零
// 副作用不变。
func TestGetConfigFilenameLocalPubKeyIgnored(t *testing.T) {
	t.Chdir(t.TempDir())
	src := filepath.Join(t.TempDir(), "local.toml")
	require.NoError(t, os.WriteFile(src, []byte(remoteTestConfig), 0o600))
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), newRemoteKeyPair(t).pub)

	local, remote, warnings, err := GetConfigFilename(src, RemoteOptions{PubKey: pemPath})

	require.NoError(t, err)
	assert.Equal(t, src, local)
	assert.Nil(t, remote, "本地路径不应返回远程源")
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0].Message, "-conf-pubkey ignored")
	_, statErr := os.Stat(filepath.Join("storage"))
	assert.True(t, os.IsNotExist(statErr), "快速路径不应创建 storage 目录")
}

// TestGetConfigFilenameRemoteSignatureMismatchFails 远程 URL 带公钥而 .sig
// 错误：报错且不落盘——落盘文件不存在时不得新建，已有旧内容时保持旧内容。
func TestGetConfigFilenameRemoteSignatureMismatchFails(t *testing.T) {
	key := newRemoteKeyPair(t)
	srv := &fakeConfigServer{content: []byte(remoteTestConfig), sig: key.sign([]byte("tampered"))}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)

	t.Run("不新建落盘文件", func(t *testing.T) {
		t.Chdir(t.TempDir())

		local, remote, warnings, err := GetConfigFilename(ts.URL+"/config.toml", RemoteOptions{AllowHTTP: true, PubKey: pemPath})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "签名")
		assert.Empty(t, local)
		assert.Nil(t, remote)
		assert.Empty(t, warnings)
		_, statErr := os.Stat(filepath.Join("storage", "config", "config.toml"))
		assert.True(t, os.IsNotExist(statErr), "验签失败不得落盘")
	})

	t.Run("已有旧内容保持不变", func(t *testing.T) {
		t.Chdir(t.TempDir())
		localPath := filepath.Join("storage", "config", "config.toml")
		require.NoError(t, os.MkdirAll(filepath.Dir(localPath), 0o755))
		require.NoError(t, os.WriteFile(localPath, []byte("# previous config\n"), 0o600))

		local, _, _, err := GetConfigFilename(ts.URL+"/config.toml", RemoteOptions{AllowHTTP: true, PubKey: pemPath})

		require.Error(t, err)
		assert.Empty(t, local)
		got, readErr := os.ReadFile(localPath)
		require.NoError(t, readErr)
		assert.Equal(t, "# previous config\n", string(got), "验签失败不得覆盖已有配置")
	})
}

// TestPullFailedVerificationKeepsPreviousValidators 验签失败不得推进条件请求
// 验证器：首拉成功记 ETag v1；远端随后换成坏内容（ETag v2、.sig 不匹配或
// 404）→ 第二次拉取报错；第三次拉取服务端实收 If-None-Match 仍为 v1（不是
// v2——若推进到 v2，远端下次会回 304，坏内容既未落盘也不会再被重试，直到
// 远端再次变更），再次命中验签路径仍报错。本地文件保持首拉的好内容。
func TestPullFailedVerificationKeepsPreviousValidators(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
	v1 := []byte("[app]\nname = \"v1\"\n")
	v2 := []byte("[app]\nname = \"v2\"\n")

	cases := []struct {
		name     string
		breakSig func(s *fakeConfigServer)
	}{
		{"签名与内容不匹配", func(s *fakeConfigServer) { s.sig = key.sign([]byte("not v2")) }},
		{"签名文件 404", func(s *fakeConfigServer) { s.sig = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &fakeConfigServer{content: v1, sig: key.sign(v1), etag: `"v1"`}
			r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

			changed, err := r.Pull(context.Background())
			require.NoError(t, err)
			require.True(t, changed)

			srv.swap(func(s *fakeConfigServer) {
				s.content = v2
				s.etag = `"v2"`
				tc.breakSig(s)
			})

			changed, err = r.Pull(context.Background())
			require.Error(t, err, "坏内容应报错")
			assert.False(t, changed)
			assert.Contains(t, err.Error(), "签名")

			changed, err = r.Pull(context.Background())
			require.Error(t, err, "远端仍是坏内容：第三次应再次报错，而非 304 当作未变更")
			assert.False(t, changed)
			assert.Contains(t, err.Error(), "签名")
			pulls := srv.requestsFor("/config.toml")
			require.Len(t, pulls, 3)
			assert.Equal(t, `"v1"`, pulls[2].ifNoneMatch, "第三次请求应仍带首拉 ETag，不得推进到失败响应的 ETag")
			got, err := os.ReadFile(local)
			require.NoError(t, err)
			assert.Equal(t, v1, got, "本地保持首拉的好内容")
		})
	}
}

// TestPullFailedWriteKeepsPreviousValidators 落盘失败同样不推进验证器：首拉
// 成功记 ETag v1；远端换成好内容 v2（签名正确）但本地落盘路径不可写 →
// 第二次拉取报错；恢复路径后第三次拉取服务端实收 If-None-Match 仍为 v1，
// 命中 200 而非 304，好内容落盘生效。
func TestPullFailedWriteKeepsPreviousValidators(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
	v1 := []byte("[app]\nname = \"v1\"\n")
	v2 := []byte("[app]\nname = \"v2\"\n")
	srv := &fakeConfigServer{content: v1, sig: key.sign(v1), etag: `"v1"`}
	r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

	changed, err := r.Pull(context.Background())
	require.NoError(t, err)
	require.True(t, changed)

	// 落盘路径的父目录换成一个普通文件：MkdirAll 必败（ENOTDIR），与运行
	// 用户是否为 root 无关
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	goodLocal := r.local
	r.local = filepath.Join(blocker, "config.toml")
	srv.swap(func(s *fakeConfigServer) {
		s.content = v2
		s.sig = key.sign(v2)
		s.etag = `"v2"`
	})

	changed, err = r.Pull(context.Background())
	require.Error(t, err, "落盘失败应报错")
	assert.False(t, changed)

	r.local = goodLocal
	changed, err = r.Pull(context.Background())
	require.NoError(t, err)
	assert.True(t, changed, "第三次应命中 200 并落盘——验证器未推进到 v2 才不会得到 304")
	pulls := srv.requestsFor("/config.toml")
	require.Len(t, pulls, 3)
	assert.Equal(t, `"v1"`, pulls[2].ifNoneMatch)
	got, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, v2, got)
}

// TestPullRejectsOversizedBody 响应体上限：配置体 10 MiB、签名体 4 KiB；
// 超限报错含「过大」与上限并点名 URL，且不落盘。
func TestPullRejectsOversizedBody(t *testing.T) {
	t.Run("签名体超限", func(t *testing.T) {
		key := newRemoteKeyPair(t)
		pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
		srv := &fakeConfigServer{
			content: []byte(remoteTestConfig),
			sig:     key.sign([]byte(remoteTestConfig)),
			sigBody: bytes.Repeat([]byte("A"), int(maxRemoteSignatureBytes)+1),
		}
		r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

		changed, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.False(t, changed)
		assert.Contains(t, err.Error(), "过大")
		assert.Contains(t, err.Error(), "4 KiB")
		assert.Contains(t, err.Error(), r.sigURL, "错误应点名签名 URL")
		_, statErr := os.Stat(local)
		assert.True(t, os.IsNotExist(statErr), "超限不得落盘")
	})

	t.Run("配置体超限", func(t *testing.T) {
		srv := &fakeConfigServer{content: bytes.Repeat([]byte("x"), int(maxRemoteConfigBytes)+1)}
		r, local := newRemoteFixture(t, srv, RemoteOptions{})

		changed, err := r.Pull(context.Background())

		require.Error(t, err)
		assert.False(t, changed)
		assert.Contains(t, err.Error(), "过大")
		assert.Contains(t, err.Error(), "10 MiB")
		assert.Contains(t, err.Error(), r.url)
		_, statErr := os.Stat(local)
		assert.True(t, os.IsNotExist(statErr), "超限不得落盘")
	})
}

// TestPullSignatureURLKeepsQuery 配置 URL 带查询串时签名地址把 .sig 插在
// 查询串之前：服务端实收 .sig 请求路径 /config.toml.sig 且 token=x 保留
// （简单拼接会得到 /config.toml?token=x.sig——查询串被吞、路径不变）。
func TestPullSignatureURLKeepsQuery(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
	srv := &fakeConfigServer{content: []byte(remoteTestConfig), sig: key.sign([]byte(remoteTestConfig))}
	r, _ := newRemoteFixtureAt(t, srv, "/config.toml?token=x", RemoteOptions{PubKey: pemPath})

	changed, err := r.Pull(context.Background())

	require.NoError(t, err)
	assert.True(t, changed)
	main := srv.requestsFor("/config.toml")
	require.Len(t, main, 1)
	assert.Equal(t, "token=x", main[0].query, "配置请求保留查询串")
	sigs := srv.requestsFor("/config.toml.sig")
	require.Len(t, sigs, 1, ".sig 请求路径应为 /config.toml.sig")
	assert.Equal(t, "token=x", sigs[0].query, ".sig 请求保留查询串")
}

// TestPullAcceptsFoldedBase64Signature 签名与公钥的 base64 容忍折行与空白：
// GNU coreutils 的 base64 缺省按 76 列折行输出，Linux 签发机产出的 .sig
// 内嵌换行是常态；手工编辑常引入空格与 Tab。三种形态都须验签通过。
func TestPullAcceptsFoldedBase64Signature(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)

	t.Run("76 列折行签名：Pull 成功", func(t *testing.T) {
		sig := base64.StdEncoding.EncodeToString(key.sign([]byte(remoteTestConfig)))
		require.Len(t, sig, 88)
		// GNU base64 缺省形态：第 76 列后折行，文件以换行收尾
		srv := &fakeConfigServer{
			content: []byte(remoteTestConfig),
			sigBody: []byte(sig[:76] + "\n" + sig[76:] + "\n"),
		}
		r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

		changed, err := r.Pull(context.Background())

		require.NoError(t, err)
		assert.True(t, changed, "折行签名应验签通过并落盘")
		got, err := os.ReadFile(local)
		require.NoError(t, err)
		assert.Equal(t, remoteTestConfig, string(got))
	})

	t.Run("签名含空格缩进：Pull 成功", func(t *testing.T) {
		sig := base64.StdEncoding.EncodeToString(key.sign([]byte(remoteTestConfig)))
		srv := &fakeConfigServer{
			content: []byte(remoteTestConfig),
			sigBody: []byte("  " + sig[:44] + "\n    " + sig[44:] + "\n"),
		}
		r, local := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

		changed, err := r.Pull(context.Background())

		require.NoError(t, err)
		assert.True(t, changed, "含空格与缩进的签名应验签通过并落盘")
		got, err := os.ReadFile(local)
		require.NoError(t, err)
		assert.Equal(t, remoteTestConfig, string(got))
	})

	t.Run("公钥 base64 文件带折行：加载成功", func(t *testing.T) {
		pub := base64.StdEncoding.EncodeToString(key.pub)
		require.Len(t, pub, 44)
		foldedPath := filepath.Join(t.TempDir(), "config-pub-folded.b64")
		require.NoError(t, os.WriteFile(foldedPath, []byte(pub[:22]+"\n"+pub[22:]+"\n"), 0o600))

		r, _, err := NewRemote("https://cfg.example.com/config.toml", filepath.Join(t.TempDir(), "config.toml"), RemoteOptions{PubKey: foldedPath})

		require.NoError(t, err)
		assert.Equal(t, []byte(key.pub), []byte(r.pub), "折行公钥应加载出同一把公钥")
	})
}

// TestRemoteCloseDropsIdleConnections Close 释放实例独占的空闲连接：同实例
// 连续拉取复用连接，Close 之后的拉取新建连接（否则空闲 TLS 连接要挂到
// IdleConnTimeout 才断）。
func TestRemoteCloseDropsIdleConnections(t *testing.T) {
	srv := &fakeConfigServer{content: []byte(remoteTestConfig)}
	r, _ := newRemoteFixture(t, srv, RemoteOptions{})

	assert.False(t, pullRecordingReuse(t, r), "首拉新建连接")
	require.True(t, pullRecordingReuse(t, r), "同实例第二次拉取应复用空闲连接")

	r.Close()

	assert.False(t, pullRecordingReuse(t, r), "Close 后空闲连接应被释放，再次拉取新建连接")
}

// pullRecordingReuse 拉取一次并回报本次连接是否复用自空闲池。
func pullRecordingReuse(t *testing.T, r *Remote) (reused bool) {
	t.Helper()
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused },
	})
	_, err := r.Pull(ctx)
	require.NoError(t, err)
	return reused
}

// TestPullConcurrentSameRemote 同一实例上的并发 Pull 无数据竞争（-race 下跑过
// 即证）：轮询器与 SIGHUP 手动触发共用同一实例，条件请求验证器的读写须在
// Pull 内串行化。多个 goroutine 同时起跑、各自连续拉取，不断言 changed，只断言
// 全部成功。
func TestPullConcurrentSameRemote(t *testing.T) {
	key := newRemoteKeyPair(t)
	pemPath, _ := writePublicKeyFiles(t, t.TempDir(), key.pub)
	srv := &fakeConfigServer{content: []byte(remoteTestConfig), sig: key.sign([]byte(remoteTestConfig))}
	r, _ := newRemoteFixture(t, srv, RemoteOptions{PubKey: pemPath})

	const workers, rounds = 4, 20
	var (
		wg   sync.WaitGroup
		errs atomic.Int32
	)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < rounds; j++ {
				if _, err := r.Pull(context.Background()); err != nil {
					errs.Add(1)
				}
			}
		}()
	}
	close(start)
	wg.Wait()

	assert.Zero(t, errs.Load(), "并发拉取应全部成功")
	assert.Len(t, srv.requestsFor("/config.toml"), workers*rounds, "每次拉取各发一次主文件请求")
	assert.Len(t, srv.requestsFor("/config.toml.sig"), 1, "串行化后只有首拉落盘、只拉一次签名")
}
