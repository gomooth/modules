package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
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

	"server-api/internal/config"
	"server-api/testhelper"
)

// 远程配置轮询器测试：httptest 明文配置中心（远程源显式放行 http——Remote 客户端
// 的证书信任不在本包可见范围，明文服务端免去 TLS 证书信任），落盘路径取
// t.TempDir；reload 多为注入的计数闭包，真实重载链路由单独用例覆盖。

// pollTestInterval 轮询器测试用间隔：多周期在百毫秒内完成，单次拉取（本机
// httptest）远小于一个周期。
const pollTestInterval = 50 * time.Millisecond

// fakeConfigCenter 配置中心替身：/config.toml 返回当前内容（无 ETag /
// Last-Modified——不支持条件请求，每次比内容；status 非 0 时按该状态码失败），
// /config.toml.sig 返回 base64 签名（sig 为 nil 时 404）。handler 在服务端
// goroutine 执行，改状态经 swap。
type fakeConfigCenter struct {
	mu       sync.Mutex
	content  []byte
	sig      []byte // 签名原始字节；nil = .sig 返回 404
	status   int    // /config.toml 响应状态；0 = 200
	requests int    // /config.toml 请求计数
}

func (s *fakeConfigCenter) swap(fn func(*fakeConfigCenter)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func (s *fakeConfigCenter) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

func (s *fakeConfigCenter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/config.toml":
		s.mu.Lock()
		s.requests++
		content, status := s.content, s.status
		s.mu.Unlock()
		if status != 0 {
			http.Error(w, "config center unavailable", status)
			return
		}
		_, _ = w.Write(content)
	case "/config.toml.sig":
		s.mu.Lock()
		sig := s.sig
		s.mu.Unlock()
		if sig == nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(sig)))
	default:
		http.NotFound(w, r)
	}
}

// pollFixture 起配置中心并构造远程源（落盘路径在独立临时目录）。pubKey 为空 =
// 不验签。
type pollFixture struct {
	srv    *fakeConfigCenter
	remote *config.Remote
	local  string
}

func newPollFixture(t *testing.T, content []byte, pubKey string) pollFixture {
	t.Helper()
	srv := &fakeConfigCenter{content: content}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	local := filepath.Join(t.TempDir(), "config.toml")
	remote, _, err := config.NewRemote(ts.URL+"/config.toml", local, config.RemoteOptions{
		AllowHTTP: true,
		PubKey:    pubKey,
	})
	require.NoError(t, err)
	t.Cleanup(remote.Close)
	return pollFixture{srv: srv, remote: remote, local: local}
}

// firstPull 启动前的首拉落盘（与启动路径同构：Boot 经 GetConfigFilename 首拉）。
func (f pollFixture) firstPull(t *testing.T) {
	t.Helper()
	changed, err := f.remote.Pull(context.Background())
	require.NoError(t, err)
	require.True(t, changed, "首拉应落盘")
}

// startPoller 构造并启动轮询器，用例收尾停机（幂等；注册晚于配置中心的
// ts.Close，LIFO 先执行——拉取 goroutine 先于服务端退出）。
func (f pollFixture) startPoller(t *testing.T, interval time.Duration, reload func() error) *remotePoller {
	t.Helper()
	p := newRemotePoller(f.remote, []string{f.local}, config.LoadOptions{}, interval, reload)
	require.NoError(t, p.Start(context.Background()))
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

// pullRecordingReuse 拉取一次并回报本次连接是否复用自空闲池。
func pullRecordingReuse(t *testing.T, r *config.Remote) (reused bool) {
	t.Helper()
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused },
	})
	_, err := r.Pull(ctx)
	require.NoError(t, err)
	return reused
}

// TestRemotePollerNoChangeNoReload 配置中心不支持条件请求且内容不变：每个周期
// 200 同内容，拉取报告未变更、不进重载链——至少 3 个周期 reload 调用 0 次。
func TestRemotePollerNoChangeNoReload(t *testing.T) {
	f := newPollFixture(t, []byte("[app]\nname = \"v1\"\n"), "")
	f.firstPull(t)

	var reloads atomic.Int32
	f.startPoller(t, pollTestInterval, func() error {
		reloads.Add(1)
		return nil
	})

	// 首拉 1 次 + 轮询至少 3 次
	require.Eventually(t, func() bool { return f.srv.requestCount() >= 4 }, 3*time.Second, 10*time.Millisecond)
	assert.Zero(t, reloads.Load(), "无变化不得进重载链")
	// 再观察两个周期仍不重载
	assert.Never(t, func() bool { return reloads.Load() > 0 }, 2*pollTestInterval, pollTestInterval/5,
		"内容持续不变时不得重载")
}

// TestRemotePollerReloadsOnChange 周期内配置中心换内容：下一周期拉取落盘并重载
// 恰一次，文件内容更新为新内容，拉取侧记一条「已变更、重载中」日志；之后内容
// 稳定不再重载。
func TestRemotePollerReloadsOnChange(t *testing.T) {
	v1 := []byte("[app]\nname = \"v1\"\n")
	v2 := []byte("[app]\nname = \"v2\"\n")
	f := newPollFixture(t, v1, "")
	f.firstPull(t)

	// 日志缓冲非并发安全：轮询 goroutine 运行期间不读，停机后再断言
	buf := captureDefaultLog(t)
	var reloads atomic.Int32
	p := f.startPoller(t, pollTestInterval, func() error {
		reloads.Add(1)
		return nil
	})

	// 至少一个周期看到旧内容：未变更不重载
	require.Eventually(t, func() bool { return f.srv.requestCount() >= 2 }, 3*time.Second, 10*time.Millisecond)
	assert.Zero(t, reloads.Load(), "换内容前不得重载")

	f.srv.swap(func(s *fakeConfigCenter) { s.content = v2 })

	require.Eventually(t, func() bool { return reloads.Load() == 1 }, 3*time.Second, 10*time.Millisecond)
	got, err := os.ReadFile(f.local)
	require.NoError(t, err)
	assert.Equal(t, v2, got, "落盘内容应更新为新内容")
	assert.Never(t, func() bool { return reloads.Load() > 1 }, 2*pollTestInterval, pollTestInterval/5,
		"新内容落盘后不得重复重载")

	require.NoError(t, p.Shutdown(context.Background()))
	assert.Equal(t, 1, strings.Count(buf.String(), "remote config changed, reloading"),
		"拉到新内容应恰记一条拉取侧日志")
}

// TestRemotePollerBadSignatureKeepsOld 公钥给了、配置中心换了内容但 .sig 未同步
// 更新：每个周期验签失败——保留旧配置（落盘文件仍旧内容、reload 调用 0 次），
// 连续失败计数累加；每次失败告警，连续达到阈值后日志升级 error。
func TestRemotePollerBadSignatureKeepsOld(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pubPath := filepath.Join(t.TempDir(), "config-pub.b64")
	require.NoError(t, os.WriteFile(pubPath, []byte(base64.StdEncoding.EncodeToString(pub)), 0o600))

	v1 := []byte("[app]\nname = \"v1\"\n")
	v2 := []byte("[app]\nname = \"v2\"\n")
	f := newPollFixture(t, v1, pubPath)
	f.srv.swap(func(s *fakeConfigCenter) { s.sig = ed25519.Sign(priv, v1) })
	f.firstPull(t)

	// 日志缓冲非并发安全：轮询 goroutine 运行期间不读，停机后再断言
	buf := captureDefaultLog(t)
	var reloads atomic.Int32
	p := f.startPoller(t, pollTestInterval, func() error {
		reloads.Add(1)
		return nil
	})

	// 签名仍是 v1 的：新内容验签必败，每周期计一次失败
	f.srv.swap(func(s *fakeConfigCenter) { s.content = v2 })

	require.Eventually(t, func() bool { return p.failures.Load() >= remotePollFailureThreshold },
		3*time.Second, 10*time.Millisecond)
	assert.Zero(t, reloads.Load(), "验签失败不得重载")
	got, err := os.ReadFile(f.local)
	require.NoError(t, err)
	assert.Equal(t, v1, got, "验签失败不得触碰落盘文件")

	require.NoError(t, p.Shutdown(context.Background()))
	logs := buf.String()
	assert.Contains(t, logs, "remote config poll failed", "每次失败应告警")
	assert.Contains(t, logs, "remote config poll failed repeatedly", "连续失败达到阈值应升级 error")
}

// TestRemotePollerFailuresResetOnSuccess 连续失败计数无粘性：配置中心故障期间
// 逐周期累加，恢复后一次成功拉取即归零；再次故障从 1 重新计数。
func TestRemotePollerFailuresResetOnSuccess(t *testing.T) {
	f := newPollFixture(t, []byte("[app]\nname = \"v1\"\n"), "")
	f.firstPull(t)

	var reloads atomic.Int32
	f.srv.swap(func(s *fakeConfigCenter) { s.status = http.StatusInternalServerError })
	p := f.startPoller(t, pollTestInterval, func() error {
		reloads.Add(1)
		return nil
	})
	require.Eventually(t, func() bool { return p.failures.Load() >= 2 }, 3*time.Second, 10*time.Millisecond)

	f.srv.swap(func(s *fakeConfigCenter) { s.status = 0 })
	require.Eventually(t, func() bool { return p.failures.Load() == 0 }, 3*time.Second, 10*time.Millisecond,
		"成功一次连续失败计数应归零")
	assert.Zero(t, reloads.Load(), "内容未变（故障期间与恢复后同内容）不重载")

	f.srv.swap(func(s *fakeConfigCenter) { s.status = http.StatusBadGateway })
	require.Eventually(t, func() bool { return p.failures.Load() >= 1 }, 3*time.Second, 10*time.Millisecond,
		"归零后再故障应重新计数")
}

// TestRemotePollerUnhotChangeRejected 配置中心下发的变更触及不可热段（app.secret）：
// 拉取成功落盘、重载链被调起但整次拒绝——当前生效配置保留旧值。reload 传 nil，
// 走生产接线（以启动期入参重跑加载链）。
func TestRemotePollerUnhotChangeRejected(t *testing.T) {
	base := "[app]\nenv = \"local\"\nname = \"base\"\nsecret = \"a\"\n"
	changed := strings.Replace(base, `secret = "a"`, `secret = "b"`, 1)
	f := newPollFixture(t, []byte(base), "")
	f.firstPull(t)
	t.Cleanup(func() { config.Swap(&config.ProjectConfig{}) })

	// 模拟启动路径：以同一份入参加载并设为生效配置
	opts := config.LoadOptions{
		StartupEnv: config.EnvResolution{Value: "local", Kind: config.EnvLocal, Source: "flag"},
		Vars:       config.MapVars(map[string]string{}),
	}
	loaded, err := config.Load([]string{f.local}, opts)
	require.NoError(t, err)
	config.Swap(loaded.Config)
	require.Equal(t, "a", config.Current().App.Secret)

	buf := captureDefaultLog(t)
	p := newRemotePoller(f.remote, []string{f.local}, opts, pollTestInterval, nil)
	require.NoError(t, p.Start(context.Background()))
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })

	before := f.srv.requestCount()
	f.srv.swap(func(s *fakeConfigCenter) { s.content = []byte(changed) })

	// 换内容后的两次轮询：第二次请求被服务端看到时，第一次拉取后的重载链已跑完
	// （拉取与重载在同一 goroutine 顺序执行）
	require.Eventually(t, func() bool { return f.srv.requestCount() >= before+2 }, 3*time.Second, 10*time.Millisecond)
	assert.Equal(t, "a", config.Current().App.Secret, "不可热段变更拒绝后当前配置不变")

	require.NoError(t, p.Shutdown(context.Background()))
	assert.Contains(t, buf.String(), "config reload rejected", "重载链应被调起并拒绝")
	assert.Contains(t, buf.String(), "app.secret", "拒绝日志应列出变更字段")
}

// TestRemotePollerLifecycle 轮询器生命周期契约：间隔非正拒绝启动；未启动即
// Shutdown 为空操作；重复 Start 报错；Shutdown 停 ticker、等 goroutine 退出并
// 释放远程源空闲连接（停机后的拉取不复用连接）；重复 Shutdown 幂等。
func TestRemotePollerLifecycle(t *testing.T) {
	f := newPollFixture(t, []byte("[app]\nname = \"v1\"\n"), "")
	f.firstPull(t)

	bad := newRemotePoller(f.remote, nil, config.LoadOptions{}, 0, nil)
	assert.Error(t, bad.Start(context.Background()), "非正间隔不得启动")

	p := newRemotePoller(f.remote, []string{f.local}, config.LoadOptions{}, time.Second, nil)
	assert.NoError(t, p.Shutdown(context.Background()), "未启动即停机应为空操作")

	require.NoError(t, p.Start(context.Background()))
	assert.Error(t, p.Start(context.Background()), "重复 Start 应报错")

	// 首拉留下的空闲连接在停机前被复用，停机时随 remote.Close 释放
	require.True(t, pullRecordingReuse(t, f.remote), "停机前同实例拉取应复用空闲连接")
	require.NoError(t, p.Shutdown(context.Background()))
	assert.False(t, pullRecordingReuse(t, f.remote), "停机应释放远程源空闲连接，再次拉取新建连接")

	assert.NoError(t, p.Shutdown(context.Background()), "重复 Shutdown 应幂等")
}

// TestRemoteSIGHUPReloadsEvenWithoutChange 远程源的 SIGHUP 手动触发不看出拉取
// 的变更标志：内容未变（Pull 报告未变更）仍调一次 reload——watch 关闭时它是
// 运维改完本地覆盖层/.env 后的唯一生效通道，也是拉取落盘成功而重载失败后
// （磁盘=新、运行=旧）的免重启恢复通道；无变化由重载链的深度比较静默吸收，
// 不在拉取侧提前短路。拉取失败则不进重载、原样报错。
func TestRemoteSIGHUPReloadsEvenWithoutChange(t *testing.T) {
	f := newPollFixture(t, []byte("[app]\nname = \"v1\"\n"), "")
	f.firstPull(t)

	var reloads atomic.Int32
	reload := newRemoteSIGHUPReload(f.remote, func() error {
		reloads.Add(1)
		return nil
	})

	require.NoError(t, reload(), "Pull 成功即无条件重载（无变化静默）")
	assert.Equal(t, int32(1), reloads.Load(), "内容未变仍应触发一次 reload")

	f.srv.swap(func(s *fakeConfigCenter) { s.status = http.StatusInternalServerError })
	require.Error(t, reload(), "拉取失败应原样报错")
	assert.Equal(t, int32(1), reloads.Load(), "拉取失败不得触发 reload")
}

// TestResolveMainConfigFilesRemoteAtMostOne 主文件清单解析：至多一个远程 URL——
// 两个远程 URL 报错（都落同一个本地文件，会相互覆盖）；一个远程 URL 加本地
// 路径时返回该远程源实例；全本地路径不返回远程源。
func TestResolveMainConfigFilesRemoteAtMostOne(t *testing.T) {
	f := newPollFixture(t, []byte("[app]\nname = \"remote\"\n"), "")
	remoteURL := f.remote.URL()
	local := filepath.Join(t.TempDir(), "local.toml")
	require.NoError(t, os.WriteFile(local, []byte("[app]\nname = \"local\"\n"), 0o600))

	t.Run("两个远程 URL 报错", func(t *testing.T) {
		t.Chdir(t.TempDir()) // 远程 URL 落盘到相对路径 storage/config/config.toml

		localnames, remote, _, err := resolveMainConfigFiles(Param{ConfigFilename: remoteURL + "," + remoteURL, AllowHTTPConfig: true})
		require.Error(t, err)
		assert.Nil(t, remote)
		assert.Nil(t, localnames)
		assert.Contains(t, err.Error(), "至多一个远程 URL")
	})

	t.Run("一个远程 URL 加本地路径", func(t *testing.T) {
		t.Chdir(t.TempDir())

		localnames, remote, _, err := resolveMainConfigFiles(Param{ConfigFilename: remoteURL + "," + local, AllowHTTPConfig: true})
		require.NoError(t, err)
		require.NotNil(t, remote, "远程 URL 应返回远程源实例")
		remote.Close()
		assert.Equal(t, []string{filepath.Join("storage", "config", "config.toml"), local}, localnames)
	})

	t.Run("全本地路径不返回远程源", func(t *testing.T) {
		_, remote, _, err := resolveMainConfigFiles(Param{ConfigFilename: local})
		require.NoError(t, err)
		assert.Nil(t, remote)
	})
}

// TestBootWiresRemotePollerAndSIGHUP 结构守护（源文本对拍，TestBootWatcherUsesLocalFile
// 同款手法）：Boot 把解析阶段收集的远程源接入轮询器（间隔取配置键的取值方法，
// 重载入参为启动期的本地路径清单与 LoadOptions——不得传原始 flag 值），轮询器与
// SIGHUP 都经 apps.Register 登记；一次性命令不起轮询但释放远程源。
func TestBootWiresRemotePollerAndSIGHUP(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(root, "internal", "bootstrap", name))
		require.NoError(t, err)
		return string(raw)
	}
	boot := read("app.go")
	cmd := read("command.go")

	assert.Contains(t, boot, "resolveMainConfigFiles(cnf)", "Boot 应经同一入口解析主文件清单并收集远程源")
	assert.Contains(t, boot, "defer remote.Close()", "Boot 解析出远程源即 defer Close：轮询关闭与早退路径同样释放")
	assert.Contains(t, boot, "ConfigPollIntervalOrDefault()", "轮询间隔应取配置键的取值方法")
	assert.Contains(t, boot, "newRemotePoller(remote, localnames, opts, interval,",
		"轮询器重载入参应为启动期的本地路径清单与 LoadOptions")
	assert.NotContains(t, boot, "newRemotePoller(remote, cnf.", "不得把原始 flag 值传进重载")
	assert.Contains(t, boot, "apps.Register(newSIGHUPApp(", "SIGHUP 应经 apps.Register 登记")
	assert.Contains(t, boot, "remote config poll disabled", "间隔置 0 应输出关闭日志")

	assert.NotContains(t, cmd, "newRemotePoller(", "一次性命令不起轮询")
	assert.Contains(t, cmd, "resolveMainConfigFiles(cnf)")
	assert.Contains(t, cmd, "remote.Close()", "一次性命令返回前应释放远程源")
}
