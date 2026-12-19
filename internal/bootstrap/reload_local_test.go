package bootstrap

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/testhelper"
)

// reloadFixture 重载测试的目录布置：临时目录 + 主文件（含一个可热段字段与
// 一个不可热段字段，供两类用例各改其一起步）；覆盖层与 .env 由用例按需补写。
// 加载入参固定：启动期环境标识 local、主变量源空表（隔离进程环境）、.env
// 显式路径——重载与初始装载共用同一份 opts，与启动路径同构。
type reloadFixture struct {
	dir      string
	mainFile string
	envFile  string
	opts     config.LoadOptions
}

// reloadBaseConfig 主文件基线内容：addr 为不可热段、cors.origins 为可热段。
const reloadBaseConfig = `[app]
name = "base"
env = "local"

[server.user]
addr = ":8000"

[server.user.cors]
origins = ["https://a.example.com"]
`

func newReloadFixture(t *testing.T) reloadFixture {
	t.Helper()
	dir := t.TempDir()
	f := reloadFixture{
		dir:      dir,
		mainFile: filepath.Join(dir, "config.toml"),
		envFile:  filepath.Join(dir, ".env"),
		opts: config.LoadOptions{
			StartupEnv: config.EnvResolution{Value: "local", Kind: config.EnvLocal, Source: "flag"},
			Vars:       config.MapVars(map[string]string{}),
		},
	}
	f.opts.EnvFile = f.envFile
	require.NoError(t, os.WriteFile(f.mainFile, []byte(reloadBaseConfig), 0o644))
	// 改包级生效配置（Swap）的用例收尾复位，保证复跑幂等
	t.Cleanup(func() { config.Swap(&config.ProjectConfig{}) })
	return f
}

// loadAndSwap 初始装载并设为生效配置（模拟启动路径的加载+生效时点）。
func (f reloadFixture) loadAndSwap(t *testing.T) {
	t.Helper()
	loaded, err := config.Load([]string{f.mainFile}, f.opts)
	require.NoError(t, err)
	config.Swap(loaded.Config)
}

// captureDefaultLog 把默认日志器换为写入缓冲的句柄，返回缓冲；用例收尾复原。
func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })
	return &buf
}

// reloadMain 以用例的入参重载主文件清单。
func (f reloadFixture) reloadMain() error {
	return reloadConfig([]string{f.mainFile}, f.opts)
}

// TestReloadConfigReadsLocalFile 热重载读本地落盘文件（语义钉子）：重载以
// 启动时的同一份入参重跑加载链，读的是磁盘当前内容（可热段落盘新值生效
// 的正向路径由 TestReloadConfigAcceptsHotChange 钉住）；解析失败（文件不
// 存在）返回错误且不 Swap（原子性）。
func TestReloadConfigReadsLocalFile(t *testing.T) {
	f := newReloadFixture(t)
	f.loadAndSwap(t)

	before := config.Current().App.Name
	assert.Error(t, reloadConfig([]string{filepath.Join(f.dir, "no-such.toml")}, f.opts))
	assert.Equal(t, before, config.Current().App.Name, "失败重载不得 Swap")
}

// TestBootWatcherUsesLocalFile 结构守护：Boot 头部一次性解析本地落盘路径
// （GetConfigFilename 恰一次），watcher 监听加载链给出的监听集合（loaded.Watch
// ——实际读取的文件加启动时可能缺席的 .env 与当前档位覆盖层），回调重载整个
// 主文件清单且与启动共用同一份 LoadOptions；不得把原始 flag 值（可能为远程
// URL）传进重载——回调若用原始配置名会形成「事件→重下载→rename→新事件」
// 自持循环。源文本对拍（archtest docs_promise 同款手法）。
func TestBootWatcherUsesLocalFile(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(root, "internal", "bootstrap", "app.go"))
	require.NoError(t, err)
	src := string(raw)

	assert.Contains(t, src, "watcher.NewFileServer(ctx, loaded.Watch,",
		"watcher 监听集合应取加载链给出的监听集合（loaded.Watch），不得只监听启动时实际读到的文件")
	assert.NotContains(t, src, "watcher.NewFileServer(ctx, loaded.Files,",
		"只监听 loaded.Files 会漏掉运行期才创建的 .env 与覆盖层")
	assert.Contains(t, src, "return reloadConfig(localnames, opts)",
		"watcher 回调应以启动时的同一份入参重载整个主文件清单")
	assert.NotContains(t, src, "reloadConfig(cnf.ConfigFilename)",
		"回调不得把原始 flag 值（可能为远程 URL）传进重载")
	assert.Equal(t, 1, strings.Count(src, "global.GetConfigFilename("),
		"Boot 内 GetConfigFilename 应恰一次（头部解析；watcher 块不得二次解析）")
}

// TestReloadConfigAcceptsHotChange 可热段变更重载生效：CORS 白名单每请求读，
// 落盘新值重载后即时生效，且不产生拒绝日志。
func TestReloadConfigAcceptsHotChange(t *testing.T) {
	f := newReloadFixture(t)
	f.loadAndSwap(t)

	buf := captureDefaultLog(t)

	changed := strings.Replace(reloadBaseConfig, "https://a.example.com", "https://b.example.com", 1)
	require.NotEqual(t, reloadBaseConfig, changed, "基线应含待改的 CORS 白名单")
	require.NoError(t, os.WriteFile(f.mainFile, []byte(changed), 0o644))

	require.NoError(t, f.reloadMain())
	assert.Equal(t, []string{"https://b.example.com"}, config.Current().Server.User.CORS.Origins,
		"可热段变更应随重载生效")
	assert.NotContains(t, buf.String(), "config reload rejected", "可热段变更不得触发拒绝日志")
}

// TestReloadConfigRejectsUnhotChange 不可热段变更拒绝重载：端口监听地址
// 构造期定型，候选配置不 Swap，当前生效配置维持旧值，并输出拒绝日志。
func TestReloadConfigRejectsUnhotChange(t *testing.T) {
	f := newReloadFixture(t)
	f.loadAndSwap(t)

	buf := captureDefaultLog(t)

	changed := strings.Replace(reloadBaseConfig, `addr = ":8000"`, `addr = ":9000"`, 1)
	require.NotEqual(t, reloadBaseConfig, changed, "基线应含待改的监听地址")
	require.NoError(t, os.WriteFile(f.mainFile, []byte(changed), 0o644))

	require.NoError(t, f.reloadMain())
	assert.Equal(t, ":8000", config.Current().Server.User.Addr, "不可热段变更拒绝后当前配置不变")
	assert.Contains(t, buf.String(), "config reload rejected", "拒绝须输出需重启日志")
	assert.Contains(t, buf.String(), "server.user.addr", "拒绝日志应列出变更字段")
}

// TestReloadConfig_RejectionHasNoStickyState 拒绝无粘性：拒绝是否发生按当次
// 候选与当前生效配置重新判定——被拒后把不可热段改回原值，下一次可热变更
// 照常被接受，不残留上次的拒绝状态。
func TestReloadConfig_RejectionHasNoStickyState(t *testing.T) {
	f := newReloadFixture(t)
	f.loadAndSwap(t)

	// 改监听地址 → 拒绝，当前配置不变
	rejected := strings.Replace(reloadBaseConfig, `addr = ":8000"`, `addr = ":9000"`, 1)
	require.NoError(t, os.WriteFile(f.mainFile, []byte(rejected), 0o644))
	require.NoError(t, f.reloadMain())
	require.Equal(t, ":8000", config.Current().Server.User.Addr, "拒绝态不 Swap")

	// 地址改回原值，再改 CORS → 被接受
	restored := strings.Replace(rejected, `addr = ":9000"`, `addr = ":8000"`, 1)
	accepted := strings.Replace(restored, "https://a.example.com", "https://b.example.com", 1)
	require.NoError(t, os.WriteFile(f.mainFile, []byte(accepted), 0o644))
	require.NoError(t, f.reloadMain())
	assert.Equal(t, []string{"https://b.example.com"}, config.Current().Server.User.CORS.Origins,
		"拒绝之后的下一次可热变更应被接受（无粘性）")
}

// TestReloadConfigReloadsOnOverlayChange 覆盖层变更随重载生效：本地覆盖层
// （config.local.toml）是启动实际读取的文件之一，其变更同样经重载落进
// 当前生效配置。
func TestReloadConfigReloadsOnOverlayChange(t *testing.T) {
	f := newReloadFixture(t)
	overlay := filepath.Join(f.dir, "config.local.toml")
	require.NoError(t, os.WriteFile(overlay, []byte("[app]\nname = \"overlay\"\n"), 0o644))
	f.loadAndSwap(t)
	require.Equal(t, "overlay", config.Current().App.Name, "基线装载应含覆盖层取值")

	require.NoError(t, os.WriteFile(overlay, []byte("[app]\nname = \"overlay2\"\n"), 0o644))
	require.NoError(t, f.reloadMain())
	assert.Equal(t, "overlay2", config.Current().App.Name, "覆盖层变更应随重载生效")
}

// TestReloadConfigReloadsOnEnvFileChange .env 变更随重载生效：.env 恒作回退
// 变量源被重载重读，喂给可热段（app.name 展示名运行期读）的变更即时生效；
// 同一 .env 喂给不可热段（app.secret）的变更则被拒绝——.env 的变更既触发
// 可热段生效、也触发不可热段拒绝，两条语义一处钉住。
func TestReloadConfigReloadsOnEnvFileChange(t *testing.T) {
	f := newReloadFixture(t)
	// 主文件 [app].name 引用 .env 的 APP_NAME，[app].secret 引用 SECRET；
	// .env 启动时在场，属启动实际读取的文件集合
	withRefs := strings.Replace(reloadBaseConfig, `name = "base"`, "name = \"${APP_NAME}\"\nsecret = \"${SECRET}\"", 1)
	require.NotEqual(t, reloadBaseConfig, withRefs, "基线应含待改的 name 行")
	require.NoError(t, os.WriteFile(f.mainFile, []byte(withRefs), 0o644))
	writeEnv := func(content string) {
		require.NoError(t, os.WriteFile(f.envFile, []byte(content), 0o644))
	}

	writeEnv("APP_NAME=first\nSECRET=a\n")
	f.loadAndSwap(t)
	require.Equal(t, "first", config.Current().App.Name, "基线装载应含 .env 取值")
	require.Equal(t, "a", config.Current().App.Secret, "基线装载应含 .env 密钥")

	// 可热段：APP_NAME 变更 → 重载反映
	writeEnv("APP_NAME=second\nSECRET=a\n")
	require.NoError(t, f.reloadMain())
	require.Equal(t, "second", config.Current().App.Name, ".env 的可热段变更应随重载生效")

	// 不可热段：SECRET 变更 → 拒绝，当前配置维持旧密钥，拒绝日志列出字段
	buf := captureDefaultLog(t)
	writeEnv("APP_NAME=second\nSECRET=b\n")
	require.NoError(t, f.reloadMain())
	assert.Equal(t, "a", config.Current().App.Secret, ".env 的不可热段变更应被拒绝、不 Swap")
	assert.Contains(t, buf.String(), "config reload rejected", "拒绝须输出需重启日志")
	assert.Contains(t, buf.String(), "app.secret", "拒绝日志应列出变更字段")
}

// TestReloadConfigReloadsOnEnvFileCreatedAtRuntime 启动时缺席、运行期才创建的
// .env 同样纳入监听并在重载时生效：监听集合无条件含 .env 路径（不依赖启动
// 时是否读到），重跑加载链重读磁盘——文档「.env 变更同样触发重载」对运行期
// 新建的文件同样成立。
func TestReloadConfigReloadsOnEnvFileCreatedAtRuntime(t *testing.T) {
	f := newReloadFixture(t)
	withRef := strings.Replace(reloadBaseConfig, `name = "base"`, "name = \"${APP_NAME}\"", 1)
	require.NotEqual(t, reloadBaseConfig, withRef, "基线应含待改的 name 行")
	require.NoError(t, os.WriteFile(f.mainFile, []byte(withRef), 0o644))
	_, err := os.Stat(f.envFile)
	require.True(t, os.IsNotExist(err), "起步时 .env 不应在场")

	loaded, err := config.Load([]string{f.mainFile}, f.opts)
	require.NoError(t, err)
	require.Equal(t, "local", loaded.Config.App.Env, "基线装载应由旗标级环境标识选层")
	config.Swap(loaded.Config)
	require.Empty(t, config.Current().App.Name, "起步时无 .env，引用落空")
	require.Contains(t, loaded.Watch, f.envFile, "启动时缺席的 .env 也应在监听集合内")

	require.NoError(t, os.WriteFile(f.envFile, []byte("APP_NAME=late\n"), 0o644))
	require.NoError(t, f.reloadMain())
	assert.Equal(t, "late", config.Current().App.Name, "运行期创建的 .env 应经重载生效")
}

// TestReloadConfig_MixedChangeRejectsWholeReload 混合变更整次拒绝：同一次落盘
// 既改不可热段又改可热段（主文件 addr+name，或 .env 的 SECRET+APP_NAME），
// 候选配置整体不 Swap——可热段的变更也不得单独生效，当前配置逐键维持旧值。
func TestReloadConfig_MixedChangeRejectsWholeReload(t *testing.T) {
	t.Run("主文件：监听地址与展示名", func(t *testing.T) {
		f := newReloadFixture(t)
		f.loadAndSwap(t)

		buf := captureDefaultLog(t)
		mixed := strings.Replace(reloadBaseConfig, `addr = ":8000"`, `addr = ":9000"`, 1)
		mixed = strings.Replace(mixed, `name = "base"`, `name = "changed"`, 1)
		require.NotEqual(t, reloadBaseConfig, mixed)
		require.NoError(t, os.WriteFile(f.mainFile, []byte(mixed), 0o644))

		require.NoError(t, f.reloadMain())
		assert.Equal(t, ":8000", config.Current().Server.User.Addr, "不可热段变更被拒")
		assert.Equal(t, "base", config.Current().App.Name, "同次落盘的可热段变更不得单独生效——整次拒绝")
		assert.Contains(t, buf.String(), "config reload rejected")
	})

	t.Run(".env：密钥与展示名", func(t *testing.T) {
		f := newReloadFixture(t)
		withRefs := strings.Replace(reloadBaseConfig, `name = "base"`, "name = \"${APP_NAME}\"\nsecret = \"${SECRET}\"", 1)
		require.NoError(t, os.WriteFile(f.mainFile, []byte(withRefs), 0o644))
		writeEnv := func(content string) {
			require.NoError(t, os.WriteFile(f.envFile, []byte(content), 0o600))
		}
		writeEnv("APP_NAME=first\nSECRET=a\n")
		f.loadAndSwap(t)
		require.Equal(t, "first", config.Current().App.Name)
		require.Equal(t, "a", config.Current().App.Secret)

		buf := captureDefaultLog(t)
		writeEnv("APP_NAME=second\nSECRET=b\n")
		require.NoError(t, f.reloadMain())
		assert.Equal(t, "a", config.Current().App.Secret, "不可热段变更被拒")
		assert.Equal(t, "first", config.Current().App.Name, "同一 .env 内的可热段变更不得单独生效——整次拒绝")
		assert.Contains(t, buf.String(), "config reload rejected")
	})
}

// TestReloadConfigEmitsWarnings 热重载的配置告警经默认日志器输出（与应用
// 日志同一出口）——重载被接受与无变化静默两路都输出（解析函数只返回告警，
// 重载回调负责输出），拒绝路径不输出告警。无变化静默只跳过 Swap 与重载
// 完成日志：运行中新增只产生告警的落盘变化（拼错段不落结构体、配置零
// 变化）仍须让人看见，生效配置指针不变。
func TestReloadConfigEmitsWarnings(t *testing.T) {
	f := newReloadFixture(t)
	f.loadAndSwap(t)

	before := config.Current()
	buf := captureDefaultLog(t)

	// 段名拼错（rate_limt）：未识别键告警；该段不落结构体，配置零变化
	withTypo := reloadBaseConfig + "\n[server.admin.rate_limt]\nip_per_minute = 1\n"
	require.NoError(t, os.WriteFile(f.mainFile, []byte(withTypo), 0o644))

	require.NoError(t, f.reloadMain())
	assert.Contains(t, buf.String(), "server.admin.rate_limt.ip_per_minute", "重载告警应经默认日志器输出")
	assert.NotContains(t, buf.String(), "config reloaded", "无变化重载不输出完成日志")
	assert.Same(t, before, config.Current(), "无变化重载不 Swap")
	assert.NotContains(t, buf.String(), "config reload rejected", "未触及不可热段的重载不得拒绝")
}

// TestReloadConfigConcurrentSingleLog 三个入口（watcher、轮询器、SIGHUP 处理器）
// 同时进入重载链只出一条重载日志：重载链串行化后后到者看到候选与当前一致，走
// 无变化静默路径。轮询器落盘后 watcher 的 fsnotify 事件与之并发是常态形态——
// Swap 本身原子，不串行化时状态仍正确但「config reloaded」与告警双发。每轮改
// 一次文件、三个 goroutine 同起点并发重载，断言完成日志恰每轮一条。
func TestReloadConfigConcurrentSingleLog(t *testing.T) {
	f := newReloadFixture(t)
	f.loadAndSwap(t)
	buf := captureDefaultLog(t)

	const rounds, entrants = 10, 3
	for i := 0; i < rounds; i++ {
		changed := strings.Replace(reloadBaseConfig, `name = "base"`, fmt.Sprintf(`name = "round-%d"`, i), 1)
		require.NoError(t, os.WriteFile(f.mainFile, []byte(changed), 0o644))

		start := make(chan struct{})
		errs := make(chan error, entrants)
		var wg sync.WaitGroup
		for g := 0; g < entrants; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if err := f.reloadMain(); err != nil {
					errs <- err
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
	}

	// 全部 goroutine 退出后再读缓冲（非并发安全）
	assert.Equal(t, rounds, strings.Count(buf.String(), "config reloaded"),
		"每轮并发重载只出一条完成日志")
	assert.Equal(t, fmt.Sprintf("round-%d", rounds-1), config.Current().App.Name, "最终生效为最后一轮")
}
