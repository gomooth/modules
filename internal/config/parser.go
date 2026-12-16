package config

import (
	"fmt"
	"log/slog"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/gomooth/pkg/storage"
	"github.com/gomooth/utils/fsutil"
	"github.com/gomooth/xerror"
)

// collectModuleExtras 模块私有配置 catch-all 收集：BurntSushi 的 map 字段
// 不吸收未匹配键（实测：无 tag 字段静默丢弃），故经 MetaData.Undecoded()
// 找出 modules.<name>.<key> 形态的未消费键、值经原始树二次解析取得，填入
// ModuleConfig.Extras。语义自演进：ModuleConfig 后续为某键加显式字段（转正）
// 后，该键离开 Undecoded、自动退出 Extras。
func collectModuleExtras(content []byte, md toml.MetaData, cfg *ProjectConfig) {
	// 未消费键索引：module -> key -> true
	extraKeys := make(map[string]map[string]bool)
	for _, key := range md.Undecoded() {
		if len(key) == 3 && key[0] == "modules" {
			module, k := key[1], key[2]
			if extraKeys[module] == nil {
				extraKeys[module] = make(map[string]bool)
			}
			extraKeys[module][k] = true
		}
	}
	if len(extraKeys) == 0 {
		return
	}

	// 值经原始树二次解析取得（结构已通过首次 Decode 验证，此处仅取值）
	var tree map[string]interface{}
	if _, err := toml.Decode(string(content), &tree); err != nil {
		return
	}
	mods, _ := tree["modules"].(map[string]interface{})

	for module, keys := range extraKeys {
		mc, ok := cfg.Modules[module]
		if !ok {
			continue
		}
		tbl, _ := mods[module].(map[string]interface{})
		for k := range keys {
			if val, exists := tbl[k]; exists {
				if mc.Extras == nil {
					mc.Extras = make(map[string]interface{})
				}
				mc.Extras[k] = val
			}
		}
		cfg.Modules[module] = mc
	}
}

// unrecognizedKeyWarnings 未识别键告警：结构体无对应字段的键（拼错的键、
// 已退役的键与段）解析器一律静默忽略——写了不生效且无人知晓（退役段在
// 配置文件里存续多个版本无人发现）。只告警不报错：存量配置带退役键不得
// 启动失败。首段为 modules 的键：恰好三段的是模块私有键（见
// collectModuleExtras），四段以上且三段前缀本身已被收进 Extras 的（嵌套表
// 随表值可达），都不算未识别；其余（经隐式中间表写下的嵌套键）无人消费，
// 按未识别告警。返回告警供调用方输出（启动与热重载都经 ParseConfig，两处
// 同时产生）；无未识别键返回 nil。
func unrecognizedKeyWarnings(md toml.MetaData) []Warning {
	// 恰好三段的 modules.* 键即被 collectModuleExtras 收进 Extras 的键：
	// 其下的嵌套键随 Extras 表值可达，不算未识别
	private := make(map[string]struct{})
	for _, key := range md.Undecoded() {
		if len(key) == 3 && key[0] == "modules" {
			private[key.String()] = struct{}{}
		}
	}

	seen := make(map[string]struct{})
	var keys []string
	for _, key := range md.Undecoded() {
		if len(key) == 0 {
			continue
		}
		if key[0] == "modules" {
			if len(key) == 3 {
				continue
			}
			if len(key) > 3 {
				if _, ok := private[key[:3].String()]; ok {
					continue
				}
			}
		}
		k := key.String()
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil
	}

	sort.Strings(keys)
	return []Warning{{Message: "config contains unrecognized keys (ignored)", Keys: keys}}
}

// Warning 配置告警：解析与校验期发现的可疑配置，只告警不报错。
type Warning struct {
	Message string   // 告警文案
	Keys    []string // 涉及的配置键或模块段名；无则为空
}

// LogWarnings 把配置告警逐条输出到默认日志器：带键的告警附 keys 属性，
// 其余只输出文案。不带 ctx——调用点在启动期与热重载回调，作用域内没有
// 请求链路 ctx。
func LogWarnings(warnings []Warning) {
	for _, w := range warnings {
		if len(w.Keys) > 0 {
			slog.Warn(w.Message, "keys", w.Keys)
			continue
		}
		slog.Warn(w.Message)
	}
}

// ParseConfig 解析配置，返回配置与解析期的告警（未识别键、段名无对应模块、
// 环境标识未识别、链路采样率未配）。解析先于日志初始化：调用方须在日志器
// 就位后经 LogWarnings 输出告警——解析期直接输出只到标准错误流、进不了
// 文件日志。校验报错时不返回告警（启动以报错为准）。
func ParseConfig(content []byte) (*ProjectConfig, []Warning, error) {
	var cfg ProjectConfig
	md, err := toml.Decode(string(content), &cfg)
	if nil != err {
		return nil, nil, err
	}

	collectModuleExtras(content, md, &cfg)
	warnings := unrecognizedKeyWarnings(md)
	warnings = append(warnings, unknownModuleWarnings(&cfg)...)

	// 环境变量覆盖启动必需项（compose / Docker secrets 注入）——先于
	// validate，校验看到的是最终值；热重载走本入口，同样生效
	if err := ApplyEnvOverrides(&cfg); err != nil {
		return nil, nil, err
	}

	cfgWarnings, err := cfg.validate()
	if nil != err {
		return nil, nil, err
	}

	return &cfg, append(warnings, cfgWarnings...), nil
}

// validate 校验配置项的合法性与唯一性约束，并返回只告警不报错的项
// （环境标识未识别、链路采样率未配）；校验报错时不返回告警。
func (cnf *ProjectConfig) validate() ([]Warning, error) {
	var warnings []Warning

	// 会话形态取值校验（空=缺省 stateless；改后需重启）
	switch cnf.App.SessionMode {
	case "", "stateless", "stateful":
	default:
		return nil, xerror.Errorf("[app].session_mode 非法取值 %q（合法：stateless=无状态+refresh token / stateful=有状态滑动过期；缺省 stateless，改后需重启）", cnf.App.SessionMode)
	}

	// 环境标识未识别的取值（未配置、拼错）按生产形态处理：告警不报错，
	// 但必须让人看见——生产配置手误时最危险的情形是处处落入非生产的
	// 宽松分支（跨域全放行、出厂密钥放行等）
	envClass := EnvClass(cnf.App.Env)
	if envClass == EnvUnrecognized {
		warnings = append(warnings, Warning{Message: fmt.Sprintf(`[app].env = %q is not a recognized value, treated as production (legal: prod, production, local, localhost, test, qa)`, cnf.App.Env)})
	}

	// 生产形态出厂默认密钥拦截（默认值随模板仓公开，不换 secret 即可
	// 伪造 JWT；显式的本地/测试环境不拦——开箱即用）。未识别取值同属
	// 生产形态：报错文案附带环境标识说明，否则部署只看到「必须更换密钥」
	// 却不知缘由
	if envClass.ProdForm() && cnf.App.Secret == DefaultExampleSecret {
		if envClass == EnvUnrecognized {
			return nil, xerror.Errorf(`[app].secret 为出厂默认值，而 [app].env = %q 不是可识别的取值（按生产环境处理）——生产环境必须更换密钥；本地或测试环境请显式配置 env（合法取值：prod/production、local/localhost、test/qa）`, cnf.App.Env)
		}
		return nil, xerror.Errorf("[app].secret 为出厂默认值——生产环境必须更换（默认值随模板公开，未更换即可伪造凭证）")
	}

	// 空 secret 早期暴露（告警而非报错：最小测试配置可以不带 secret，报错会
	// 波及大量用例）：空 secret 能通过启动期的其余全部检查，进程看似健康，
	// 直到首次登录签发 JWT 时才失败
	if cnf.App.Secret == "" {
		warnings = append(warnings, Warning{
			Message: "[app].secret 为空：JWT 无法签发，登录会失败——请设置 [app].secret 后重启",
			Keys:    []string{"app.secret"},
		})
	}

	// 凭证加密密钥为空同样是告警而非报错：留空 = 不启用，凭证相关功能
	// 不可用（secrets.Encrypt / Decrypt 返回 ErrNotConfigured）——启动期暴露，
	// 免得到首次保存凭证时才发现
	if cnf.App.EncryptionKey == "" {
		warnings = append(warnings, Warning{
			Message: "[app].encryption_key 为空：凭证相关功能不可用——请设置 [app].encryption_key 后重启（留空 = 不启用）",
			Keys:    []string{"app.encryption_key"},
		})
	}

	// 链路采样率缺省零值显式告警（sample_ratio 缺省 0.0=全丢弃——enabled
	// 漏配 ratio 即静默无 span，排障盲区；不报错：保留理论上有意全丢的场景）
	if cnf.App.Trace.Enabled && cnf.App.Trace.SampleRatio <= 0 {
		warnings = append(warnings, Warning{Message: "[app.trace] enabled but sample_ratio unset (0.0) — all spans dropped; set sample_ratio = 1.0 to sample all"})
	}

	// 端口隔离模式取值校验（遍历 serverIsolation 登记表——新端口随登记自动
	// 纳入校验；先于持久化守卫：storage 禁用态也必须报非法值，守卫提前返回
	// 会让本校验静默失效——校验落位陷阱用例见 parser_test）
	for _, port := range IsolationPorts() {
		if mode, _ := ServerIsolation(cnf, port); mode != "path" && mode != "domain" {
			return nil, xerror.Errorf("[server.%s].isolation 非法取值 %q（合法：path=目录隔离 / domain=域名隔离；缺省 admin/user=path、openapi=domain，改后需重启）", port, mode)
		}
	}

	// HTTP 缓存路由规则校验（三端口始终校验，与 enabled 无关）
	for _, portRules := range []struct {
		port  string
		rules []HTTPCacheRule
	}{
		{"user", cnf.Server.User.Cache.Rules},
		{"admin", cnf.Server.Admin.Cache.Rules},
		{"openapi", cnf.Server.OpenAPI.Cache.Rules},
	} {
		for i, r := range portRules.rules {
			if r.Path == "" || !strings.HasPrefix(r.Path, "/") {
				return nil, xerror.Errorf("[server.%s].cache.rules[%d].path 非法取值 %q（须为以 / 开头的路由模板，如 /user/account/users/:id）", portRules.port, i, r.Path)
			}
			// 开放面单独提示：开放面不支持公开匿名缓存，通用提示会把 public 列为合法、自相矛盾
			if portRules.port == "openapi" && r.Scope != "" {
				return nil, xerror.Errorf("[server.%s].cache.rules[%d].scope 非法取值 %q（合法：缺省=受保护路由；开放面不支持 public）", portRules.port, i, r.Scope)
			}
			if r.Scope != "" && r.Scope != HTTPCacheScopePublic {
				return nil, xerror.Errorf("[server.%s].cache.rules[%d].scope 非法取值 %q（合法：缺省=受保护路由 / public=公开路由）", portRules.port, i, r.Scope)
			}
			if portRules.port == "openapi" && r.ByUser != nil && !*r.ByUser {
				return nil, xerror.Errorf("[server.%s].cache.rules[%d].by_user 不支持 false（开放面缓存恒按应用维度，by_user 只在用户端/管理端的规则里有意义）", portRules.port, i)
			}
		}
	}

	// 定时任务超时取值校验（>=0 的整数秒；0=关闭，缺省 DefaultJobTimeout）
	if cnf.Job.Timeout != nil && *cnf.Job.Timeout < 0 {
		return nil, xerror.Errorf("[job].timeout 非法取值 %d（合法：>=0 的整数秒，0 = 关闭；缺省 %d）", *cnf.Job.Timeout, int64(DefaultJobTimeout/time.Second))
	}

	// 持久存储未启用时跳过连接校验
	if !cnf.Data.Persistent.Enabled {
		return warnings, nil
	}

	// 数据库连接名唯一且非空
	seen := make(map[string]bool)
	for _, conn := range cnf.Data.Persistent.Connects {
		if conn.Name == "" {
			return nil, xerror.New("database connect name is empty")
		}
		if seen[conn.Name] {
			return nil, xerror.Errorf("database connect name duplicated: %s", conn.Name)
		}
		seen[conn.Name] = true
	}
	return warnings, nil
}

const exampleConfigFilename = "config.example.toml" // APP 配置样例文件

func GetConfigFilename(filename string) (string, error) {
	// 快速路径：显式本地路径直接返回，零副作用（不建目录、不落盘）。
	// 历史缺陷：无条件先执行 storage.Disk("config").Path() 触发 MkdirAll，
	// 纯查询也会在 CWD 下建出 storage/config。
	if len(filename) > 0 &&
		!strings.HasPrefix(filename, "https://") && !strings.HasPrefix(filename, "http://") {
		return filename, nil
	}

	cnfPath := storage.Disk("config")
	basePath, err := cnfPath.Path()
	if err != nil {
		return "", xerror.Wrap(err, "get config path failed")
	}
	exampleFilename := path.Join(basePath, exampleConfigFilename)
	localFilename := strings.ReplaceAll(exampleFilename, ".example.", ".")
	if len(filename) == 0 {
		if fsutil.Exist(localFilename) {
			return localFilename, nil
		}

		// 如果文件不存在，自动复制
		if !fsutil.Exist(exampleFilename) {
			return "", xerror.New("配置模板文件不存在")
		}

		if _, err := fsutil.Copy(exampleFilename, localFilename); nil != err {
			return "", xerror.Wrap(err, "复制配置模板失败")
		}

		return localFilename, nil
	}

	// 如果是远程连接，则从远程下载
	if err := fsutil.Download(localFilename, filename); nil != err {
		return "", xerror.Wrapf(err, "get config from remote failed, url=%s", filename)
	}
	return localFilename, nil
}

func ClearConfigExampleFile() {
	cnfPath := storage.Disk("config")
	basePath, err := cnfPath.Path()
	if err != nil {
		return
	}
	exampleFilename := path.Join(basePath, exampleConfigFilename)
	_ = os.Remove(exampleFilename)
}
