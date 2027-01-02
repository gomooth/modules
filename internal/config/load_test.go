package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeCfg 在 dir 下写名为 name 的配置文件，返回完整路径。
func writeCfg(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

// TestLoad_AppliesOverlayAndDotenv 加载链全流程：主文件叠加环境档位覆盖层，
// 变量引用按 .env 与变量源展开；Files 按加载序记录主文件、覆盖层与 .env。
// 主变量源显式给出（空表）时 .env 仍作回退生效、进程环境不参与——钉住
// 「指定来源与 .env 互为补充」的取值次序。
func TestLoad_AppliesOverlayAndDotenv(t *testing.T) {
	dir := t.TempDir()
	writeCfg(t, dir, "config.toml", "[app]\nsecret=\"${SECRET}\"\n[server.user]\naddr=\":8000\"\n")
	writeCfg(t, dir, "config.local.toml", "[server.user]\naddr=\":9000\"\n")
	writeCfg(t, dir, ".env", "SECRET=abc\n")

	loaded, err := Load([]string{filepath.Join(dir, "config.toml")}, LoadOptions{
		StartupEnv: EnvResolution{Value: "local", Kind: EnvLocal, Source: "flag"},
		Vars:       MapVars(map[string]string{}),
	})

	require.NoError(t, err)
	assert.Equal(t, "abc", loaded.Config.App.Secret, "secret 应经 .env 的变量展开取得")
	assert.Equal(t, ":9000", loaded.Config.Server.User.Addr, "覆盖层的地址应生效")
	assert.Equal(t, []string{
		filepath.Join(dir, "config.toml"),
		filepath.Join(dir, "config.local.toml"),
		filepath.Join(dir, ".env"),
	}, loaded.Files, "Files 应按加载序记录主文件、覆盖层与 .env（绝对路径）")
}

// TestLoad_NoOverlayEqualsParseConfig 无覆盖层、无 .env 时，Load 与
// ParseConfig 对同一主文件内容产出一致的配置。
func TestLoad_NoOverlayEqualsParseConfig(t *testing.T) {
	dir := t.TempDir()
	content := "[app]\nsecret=\"${SECRET}\"\n[server.user]\naddr=\":8000\"\n"
	main := writeCfg(t, dir, "config.toml", content)

	loaded, err := Load([]string{main}, LoadOptions{})
	require.NoError(t, err)

	parsed, _, err := ParseConfig([]byte(content))
	require.NoError(t, err)

	assert.Equal(t, parsed, loaded.Config)
}

// TestLoad_MultipleMainFilesInOrder 多主文件依序合并：后者覆盖前者（深合并），
// 未被后文提及的键保留前文取值。
func TestLoad_MultipleMainFilesInOrder(t *testing.T) {
	dir := t.TempDir()
	a := writeCfg(t, dir, "a.toml", "[app]\nname=\"a\"\n[server.user]\naddr=\":1\"\n")
	b := writeCfg(t, dir, "b.toml", "[app]\nname=\"b\"\n")

	loaded, err := Load([]string{a, b}, LoadOptions{})

	require.NoError(t, err)
	assert.Equal(t, "b", loaded.Config.App.Name, "后一主文件的同名键应覆盖前一文件")
	assert.Equal(t, ":1", loaded.Config.Server.User.Addr, "后文未提及的键保留前文取值")
	assert.Equal(t, []string{a, b}, loaded.Files)
}

// TestLoad_ProfileFromFlagOverridesFileEnv 启动期档位优先于主文件 [app].env：
// 旗标给出 prod 时叠加 config.prod.toml，文件里的 local 不参与选层。
func TestLoad_ProfileFromFlagOverridesFileEnv(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nenv=\"local\"\n")
	writeCfg(t, dir, "config.prod.toml", "[app]\nname=\"p\"\n")

	loaded, err := Load([]string{main}, LoadOptions{
		StartupEnv: EnvResolution{Value: "prod", Kind: EnvProd, Source: "flag"},
	})

	require.NoError(t, err)
	assert.Equal(t, "p", loaded.Config.App.Name, "prod 覆盖层应生效而非文件里的 local 档位")
	assert.Equal(t, "prod", loaded.Config.App.Env, "启动期环境标识应写入最终配置")
}

// TestLoad_OverlayMissingIsFine 档位对应的覆盖层文件不存在不是错误：只加载
// 主文件，Files 不含覆盖层。
func TestLoad_OverlayMissingIsFine(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")

	loaded, err := Load([]string{main}, LoadOptions{
		StartupEnv: EnvResolution{Value: "prod", Kind: EnvProd, Source: "flag"},
	})

	require.NoError(t, err)
	assert.Equal(t, []string{main}, loaded.Files)
}

// TestLoad_NoInjectionThroughVariable 变量值只落到被引用的键上、不参与结构
// 解析：值里带引号、换行与段头的字符串不会拆出新的配置段。
func TestLoad_NoInjectionThroughVariable(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nenv=\"${EVIL}\"\n")
	injected := "x\"\n[app]\nsecret=\"injected"

	loaded, err := Load([]string{main}, LoadOptions{
		Vars: MapVars(map[string]string{"EVIL": injected}),
	})

	require.NoError(t, err)
	assert.Equal(t, injected, loaded.Config.App.Env, "变量值应原样落到被引用的键")
	assert.Empty(t, loaded.Config.App.Secret, "变量值里的段头不得注入出新的配置键")
}

// TestLoad_NestedUnknownKeyWarnsViaUndecoded 覆盖层带入的未识别嵌套键经编码
// 回文本后的解码元数据告警，并点名完整键路径。
func TestLoad_NestedUnknownKeyWarnsViaUndecoded(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n[server.user]\naddr=\":8000\"\n")
	writeCfg(t, dir, "config.local.toml", "[server.user]\ntypo_key=1\n")

	loaded, err := Load([]string{main}, LoadOptions{
		StartupEnv: EnvResolution{Value: "local", Kind: EnvLocal, Source: "flag"},
	})

	require.NoError(t, err)
	var found *Warning
	for i := range loaded.Warnings {
		if strings.Contains(loaded.Warnings[i].Message, "unrecognized keys") {
			found = &loaded.Warnings[i]
			break
		}
	}
	require.NotNil(t, found, "未识别键应产生告警")
	assert.Contains(t, found.Keys, "server.user.typo_key", "告警应点名完整键路径")
}

// TestParseConfig_ExpandsProcessEnv ParseConfig 对进程环境变量做引用展开。
func TestParseConfig_ExpandsProcessEnv(t *testing.T) {
	t.Setenv("QST_TEST_X", "v")

	cfg, _, err := ParseConfig([]byte("[app]\nname=\"${QST_TEST_X}\"\n"))

	require.NoError(t, err)
	assert.Equal(t, "v", cfg.App.Name)
}

// TestLoad_RejectsRequiredVar 必选变量（${NAME:?msg}）未设置时加载报错，
// 错误点名配置键与消息。
func TestLoad_RejectsRequiredVar(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"${SECRET:?需要}\"\n")

	_, err := Load([]string{main}, LoadOptions{Vars: MapVars(map[string]string{})})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "app.secret")
	assert.Contains(t, err.Error(), "需要")
}

// TestLoad_UnrecognizedStartupEnvSkipsOverlay 启动期环境标识给出未识别取值
// 时按生产形态处理：不回落主文件 [app].env 推导档位、不叠加文件档位的覆盖
// 层，最终配置保留启动期取值。
func TestLoad_UnrecognizedStartupEnvSkipsOverlay(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nenv=\"local\"\n")
	writeCfg(t, dir, "config.local.toml", "[app]\nname=\"from-local\"\n")

	loaded, err := Load([]string{main}, LoadOptions{
		StartupEnv: EnvResolution{Value: "staging", Kind: EnvUnrecognized, Source: "flag"},
	})

	require.NoError(t, err)
	assert.Equal(t, []string{main}, loaded.Files, "未识别的环境标识不得叠加文件档位覆盖层")
	assert.Equal(t, "staging", loaded.Config.App.Env, "最终配置应保留启动期取值")
	assert.Empty(t, loaded.Config.App.Name, "文件档位覆盖层不应生效")
}

// TestLoad_DotenvAppEnvDrivesOverlay .env 的 <前缀>_APP_ENV 是环境标识的输入：
// 旗标与进程环境都未给出时，.env 写 QST_APP_ENV=local 即按 local 档位叠加覆盖
// 层，命中值写入最终配置的 [app].env。
func TestLoad_DotenvAppEnvDrivesOverlay(t *testing.T) {
	t.Setenv("QST_ENV_PREFIX", "")
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")
	writeCfg(t, dir, "config.local.toml", "[app]\nname=\"overlay\"\n")
	writeCfg(t, dir, ".env", "QST_APP_ENV=local\n")

	loaded, err := Load([]string{main}, LoadOptions{Vars: MapVars(map[string]string{})})

	require.NoError(t, err)
	assert.Equal(t, "local", loaded.Config.App.Env, ".env 的 <前缀>_APP_ENV 应成为最终配置的环境标识")
	assert.Equal(t, "overlay", loaded.Config.App.Name, "local 档覆盖层应随 .env 给出的档位叠加")
	assert.Equal(t, []string{
		filepath.Join(dir, "config.toml"),
		filepath.Join(dir, "config.local.toml"),
		filepath.Join(dir, ".env"),
	}, loaded.Files, "Files 应含实际叠加的覆盖层与 .env")
}

// TestLoad_FlagBeatsDotenvAppEnv 环境标识优先级：旗标 > 进程环境 > .env > 配置
// 文件——旗标给出 prod 时 .env 的 local 不参与选层。
func TestLoad_FlagBeatsDotenvAppEnv(t *testing.T) {
	t.Setenv("QST_ENV_PREFIX", "")
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")
	writeCfg(t, dir, "config.prod.toml", "[app]\nname=\"prod-overlay\"\n")
	writeCfg(t, dir, "config.local.toml", "[app]\nname=\"local-overlay\"\n")
	writeCfg(t, dir, ".env", "QST_APP_ENV=local\n")

	loaded, err := Load([]string{main}, LoadOptions{
		StartupEnv: EnvResolution{Value: "prod", Kind: EnvProd, Source: "flag"},
		Vars:       MapVars(map[string]string{}),
	})

	require.NoError(t, err)
	assert.Equal(t, "prod", loaded.Config.App.Env, "旗标给出的环境标识优先于 .env")
	assert.Equal(t, "prod-overlay", loaded.Config.App.Name, "应叠加旗标档位的覆盖层而非 .env 档位")
	assert.NotContains(t, loaded.Files, filepath.Join(dir, "config.local.toml"), ".env 档位的覆盖层不得叠加")
}

// TestLoad_EnvReferenceDoesNotDriveOverlay [app].env 写成变量引用不参与选层：
// 档位推导发生在变量展开之前，看到的是引用字面——最终环境标识按展开值归类，
// 但不叠加任何覆盖层。环境标识须经旗标或 <前缀>_APP_ENV（进程环境 / .env）
// 给出。
func TestLoad_EnvReferenceDoesNotDriveOverlay(t *testing.T) {
	t.Setenv("QST_ENV_PREFIX", "")
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nenv=\"${PROFILE_VAR}\"\nsecret=\"s\"\n")
	writeCfg(t, dir, "config.local.toml", "[app]\nname=\"overlay\"\n")
	writeCfg(t, dir, ".env", "PROFILE_VAR=local\n")

	loaded, err := Load([]string{main}, LoadOptions{Vars: MapVars(map[string]string{})})

	require.NoError(t, err)
	assert.Equal(t, "local", loaded.Config.App.Env, "引用展开后的值即最终环境标识")
	assert.Equal(t, []string{filepath.Join(dir, "config.toml"), filepath.Join(dir, ".env")}, loaded.Files,
		"变量引用形态的环境标识不得参与覆盖层选层")
}

// TestLoad_DisableDotenvSkipsEnvFile 禁用 .env：文件在场也不读——引用落空、
// Files 不含 .env、.env 的 <前缀>_APP_ENV 同样不参与环境标识（测试进程据此
// 与开发者本机的 .env 隔离）。
func TestLoad_DisableDotenvSkipsEnvFile(t *testing.T) {
	t.Setenv("QST_ENV_PREFIX", "")
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"${SECRET}\"\n")
	writeCfg(t, dir, "config.local.toml", "[app]\nname=\"overlay\"\n")
	writeCfg(t, dir, ".env", "SECRET=from-dotenv\nQST_APP_ENV=local\n")

	loaded, err := Load([]string{main}, LoadOptions{
		DisableDotenv: true,
		Vars:          MapVars(map[string]string{}),
	})

	require.NoError(t, err)
	assert.Empty(t, loaded.Config.App.Secret, "禁用 .env 后引用不得取到 .env 的值")
	assert.Equal(t, []string{filepath.Join(dir, "config.toml")}, loaded.Files, "禁用 .env 后 Files 不得含 .env")
	assert.Equal(t, []string{filepath.Join(dir, "config.toml")}, loaded.Watch, "禁用 .env 后监听集合不得含 .env")
	assert.Empty(t, loaded.Config.App.Env, "禁用 .env 后其 <前缀>_APP_ENV 不得成为环境标识")
	assert.Empty(t, loaded.Config.App.Name, "禁用 .env 时不按其档位叠加覆盖层")
}

// TestLoad_WatchSetIncludesAbsentFiles 监听集合在 Files 之外无条件纳入 .env 与
// 各主文件当前档位的覆盖层——启动时不存在、运行期才创建的文件同样要触发
// 重载；已在 Files 里的不重复。
func TestLoad_WatchSetIncludesAbsentFiles(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")
	startupEnv := EnvResolution{Value: "local", Kind: EnvLocal, Source: "flag"}

	absent, err := Load([]string{main}, LoadOptions{StartupEnv: startupEnv, Vars: MapVars(map[string]string{})})
	require.NoError(t, err)
	assert.Equal(t, []string{main}, absent.Files)
	assert.Equal(t, []string{
		main,
		filepath.Join(dir, ".env"),
		filepath.Join(dir, "config.local.toml"),
	}, absent.Watch, ".env 与当前档位覆盖层启动时缺席也应进监听集合")

	writeCfg(t, dir, ".env", "SECRET=from-dotenv\n")
	writeCfg(t, dir, "config.local.toml", "[app]\nname=\"overlay\"\n")
	present, err := Load([]string{main}, LoadOptions{StartupEnv: startupEnv, Vars: MapVars(map[string]string{})})
	require.NoError(t, err)
	assert.Equal(t, []string{
		main,
		filepath.Join(dir, "config.local.toml"),
		filepath.Join(dir, ".env"),
	}, present.Files)
	assert.ElementsMatch(t, present.Files, present.Watch, "全部在场时监听集合与 Files 一致、不重复")
}

// TestLoad_WatchSetOmitsOverlayWithoutProfile 档位为空（无环境标识、主文件也无
// [app].env）时不叠加覆盖层，监听集合也不含任何覆盖层。
func TestLoad_WatchSetOmitsOverlayWithoutProfile(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")

	loaded, err := Load([]string{main}, LoadOptions{Vars: MapVars(map[string]string{})})

	require.NoError(t, err)
	assert.Equal(t, []string{main, filepath.Join(dir, ".env")}, loaded.Watch, "无档位时监听集合只含主文件与 .env")
}

// TestLoad_WatchSetOmitsDotenvInMissingDir -env-file 指向不存在的目录时 .env
// 不进监听集合：目录不存在监听无从挂载，加进集合会让 watcher 启动失败——
// 按未提供处理，与「文件不存在不报错」同口径。
func TestLoad_WatchSetOmitsDotenvInMissingDir(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")
	envFile := filepath.Join(dir, "missing-dir", ".env")

	loaded, err := Load([]string{main}, LoadOptions{
		EnvFile: envFile,
		Vars:    MapVars(map[string]string{}),
	})

	require.NoError(t, err)
	assert.Equal(t, []string{main}, loaded.Watch, "缺失目录的 .env 不应进监听集合")
	assert.NotContains(t, loaded.Files, envFile)
}

// TestLoad_DotenvParseErrorNamesFile .env 解析失败时错误带文件路径——只有行号
// 时多文件部署无从定位是哪个 .env。
func TestLoad_DotenvParseErrorNamesFile(t *testing.T) {
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")
	envFile := writeCfg(t, dir, ".env", "BROKEN\n")

	_, err := Load([]string{main}, LoadOptions{Vars: MapVars(map[string]string{})})

	require.Error(t, err)
	assert.Contains(t, err.Error(), envFile, ".env 解析错误应点名文件路径")
	assert.Contains(t, err.Error(), "第 1 行", "原始解析错误应保留")
}

// TestLoad_MultiMainFilesNoLayerSectionWarning 多主文件是受支持的加载路径，
// 不是分层覆盖：后一主文件新增顶层段时不发「overlay 引入 base 没有的顶层
// 段」告警，段照常并入。
func TestLoad_MultiMainFilesNoLayerSectionWarning(t *testing.T) {
	dir := t.TempDir()
	a := writeCfg(t, dir, "a.toml", "[app]\nname=\"a\"\n")
	b := writeCfg(t, dir, "b.toml", "[app]\nname=\"b\"\n[job]\ntimeout=1\n")

	loaded, err := Load([]string{a, b}, LoadOptions{})

	require.NoError(t, err)
	_, ok := findWarning(loaded.Warnings, "overlay introduces top-level section missing from base")
	assert.False(t, ok, "主文件间合并不得发分层覆盖告警, got: %+v", loaded.Warnings)
	require.NotNil(t, loaded.Config.Job.Timeout)
	assert.Equal(t, int64(1), *loaded.Config.Job.Timeout, "后一主文件新增的顶层段应照常并入")
}

// TestLoad_MultiMainFilesAppendTableArrays 多主文件的表数组跨文件追加：各
// 文件的 [[data.persistent.connects]] 合并后全量保留（与分层覆盖的追加语义
// 一致），不是后文整体接管。
func TestLoad_MultiMainFilesAppendTableArrays(t *testing.T) {
	dir := t.TempDir()
	a := writeCfg(t, dir, "a.toml", `[data.persistent]
enabled = true

[[data.persistent.connects]]
name = "first"
type = "sqlite"
dsn = "file:first.db"
`)
	b := writeCfg(t, dir, "b.toml", `[[data.persistent.connects]]
name = "second"
type = "sqlite"
dsn = "file:second.db"
`)

	loaded, err := Load([]string{a, b}, LoadOptions{})

	require.NoError(t, err)
	require.Len(t, loaded.Config.Data.Persistent.Connects, 2, "两个主文件的表数组应追加合并")
	assert.Equal(t, "first", loaded.Config.Data.Persistent.Connects[0].Name)
	assert.Equal(t, "second", loaded.Config.Data.Persistent.Connects[1].Name)
}

// TestLoad_UnreadableOverlayErrors 覆盖层存在但不可读（权限位 0000）时如实
// 报错并点名文件，不得静默当成未提供。
func TestLoad_UnreadableOverlayErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限位约束")
	}
	dir := t.TempDir()
	main := writeCfg(t, dir, "config.toml", "[app]\nsecret=\"s\"\n")
	overlay := writeCfg(t, dir, "config.prod.toml", "[app]\nname=\"p\"\n")
	require.NoError(t, os.Chmod(overlay, 0o000))
	if fi, err := os.Stat(overlay); err != nil || fi.Mode().Perm() != 0 {
		t.Skip("文件系统不保留 0000 权限位，无法模拟不可读覆盖层")
	}

	_, err := Load([]string{main}, LoadOptions{
		StartupEnv: EnvResolution{Value: "prod", Kind: EnvProd, Source: "flag"},
	})

	require.Error(t, err, "覆盖层不可读应报错而非静默跳过")
	assert.Contains(t, err.Error(), "config.prod.toml")
}

// TestExampleConfigParsesClean 仓库自检：出厂 example 在干净环境（相关变量
// 未设置）下可解析，密钥类键全部落空值——明文密钥不进仓，起步经 .env 或
// 环境变量注入；带内建缺省的键取到缺省值。
func TestExampleConfigParsesClean(t *testing.T) {
	// example 引用的变量逐个钉空：断言与开发者本机环境（shell 里可能导出
	// 同名变量）脱钩；`${VAR:-缺省}` 对设置但为空同样取缺省，取值不受扰动
	for _, name := range []string{
		"SECRET", "ENCRYPTION_KEY", "ADMIN_ACCOUNT", "ADMIN_PASSWORD", "DB_DSN",
		"REDIS_AUTH", "CACHE_REDIS_AUTH", "LOCKER_REDIS_AUTH", "MQ_REDIS_AUTH",
		"HTTP_CACHE_REDIS_AUTH",
	} {
		t.Setenv(name, "")
	}

	// 仓根经 cwd 定位（不经 testhelper——它 import 本包，同包测试文件引用会成环；
	// 也不用 runtime.Caller 的文件路径——本仓构建与测试统一 -trimpath，那是模块相对路径）：
	// go test 以包目录为 cwd，上两级即仓根
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err, "应能取到仓根绝对路径")
	raw, err := os.ReadFile(filepath.Join(root, "storage", "config", "config.example.toml"))
	require.NoError(t, err, "example 配置文件应随仓存在")

	cfg, _, err := ParseConfig(raw)
	require.NoError(t, err, "出厂 example 应可解析，got err: %v", err)
	assert.Empty(t, cfg.App.Secret, "example 密钥应为变量形态，干净环境解析为空")
	assert.Empty(t, cfg.App.EncryptionKey, "凭证加密密钥应为变量形态，干净环境解析为空")
	require.NotEmpty(t, cfg.Data.Persistent.Connects, "example 应含缺省数据库连接")
	assert.Equal(t, "storage/db/platform.db", cfg.Data.Persistent.Connects[0].Dsn, "DSN 应经变量引用取到内建缺省")
	assert.Empty(t, cfg.App.Admin.Password, "管理员初始密码应为变量形态，干净环境解析为空")
}
