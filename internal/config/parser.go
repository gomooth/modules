package config

import (
	"context"
	"fmt"
	"log/slog"
	"math"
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
// ModuleConfig.Extras。只收未登记配置结构体的模块：登记了结构体的段由
// decodeModuleConfigs 按结构体解码，未进结构体的键走告警、不进 Extras。
// 语义自演进：ModuleConfig 后续为某键加显式字段（转正）后，该键离开
// Undecoded、自动退出 Extras。
func collectModuleExtras(content []byte, md toml.MetaData, cfg *ProjectConfig) {
	// 未消费键索引：module -> key -> true
	extraKeys := make(map[string]map[string]bool)
	for _, key := range md.Undecoded() {
		if len(key) == 3 && key[0] == "modules" {
			module, k := key[1], key[2]
			if declaredModuleConfig(module) != nil {
				continue
			}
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
// collectModuleExtras），四段以上且三段前缀本身已被收进 Extras 的（嵌套
// 表随表值可达）都不算未识别——隐式中间表（写 [modules.x.a.b] 而不写
// [modules.x.a] 表头）经解析管线的编码回文本同样物化为三段键，整棵子树
// 随 Extras 可达；非 modules 段的未识别嵌套键按未识别告警。登记了配置
// 结构体的模块段整段跳过：段内哪些键进了结构体以模块级解码为准（整树
// 解码看不到模块结构体的字段），其未消费键由 decodeModuleConfigs 加
// modules.<name>. 前缀后经 extraKeys 传入，与整树的未识别键合并（去重、
// 字母序）走同一条告警。返回告警供调用方输出（启动与热重载都经
// ParseConfig，两处同时产生）；无未识别键返回 nil。
func unrecognizedKeyWarnings(md toml.MetaData, extraKeys []string) []Warning {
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
	add := func(k string) {
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for _, key := range md.Undecoded() {
		if len(key) == 0 {
			continue
		}
		if key[0] == "modules" {
			if len(key) >= 2 && declaredModuleConfig(key[1]) != nil {
				continue
			}
			if len(key) == 3 {
				continue
			}
			if len(key) > 3 {
				if _, ok := private[key[:3].String()]; ok {
					continue
				}
			}
		}
		add(key.String())
	}
	for _, k := range extraKeys {
		add(k)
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
// 登记了结构体却不在清单的模块名、环境标识未识别、链路采样率未配）。单文件
// 入口：无覆盖层叠加，变量引用按进程环境展开。解析先于日志初始化：调用方须
// 在日志器就位后经 LogWarnings 输出告警——解析期直接输出只到标准错误流、
// 进不了文件日志。校验报错时不返回告警（启动以报错为准）。
func ParseConfig(content []byte) (*ProjectConfig, []Warning, error) {
	tree, md, err := decodeTree(content)
	if nil != err {
		return nil, nil, err
	}
	return assemble([]loadedLayer{{tree: tree, md: md}}, LoadOptions{})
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

	// 数值口径校验（负数与越界解析期报错）：先于下方「持久存储未启用提前
	// 返回」——storage 禁用态下数值键照样要报（校验落位陷阱，同端口隔离校验）
	if err := cnf.validateNumeric(); err != nil {
		return nil, err
	}

	// 持久存储未启用时跳过连接校验
	if !cnf.Data.Persistent.Enabled {
		return warnings, nil
	}

	// 数据库连接名唯一且非空；连接池参数随同一循环校验（同门控）
	seen := make(map[string]bool)
	for _, conn := range cnf.Data.Persistent.Connects {
		if conn.Name == "" {
			return nil, xerror.New("database connect name is empty")
		}
		if seen[conn.Name] {
			return nil, xerror.Errorf("database connect name duplicated: %s", conn.Name)
		}
		seen[conn.Name] = true
		if err := conn.validatePool(); err != nil {
			return nil, err
		}
	}
	return warnings, nil
}

// validateNumeric 数值口径校验：数值键负数即报错，带上界的键越界即报错，首个
// 错误即返回——启动与热重载同口径（重载候选校验不过即拒绝重载）。0 一律放行：
// 缺省型取缺省（消费点经取值方法），合法零型取自身语义（定时任务超时关闭、
// Redis 库号、单进程机器 ID、采样率全丢弃）。此前除 [job].timeout 外负数一律
// 静默放行，靠消费点收敛或启动期才报。连接池参数不在此：连接只在持久存储
// 启用时校验，随 validate 的连接名循环同门控（见 dBConnectConfig.validatePool）。
func (cnf *ProjectConfig) validateNumeric() error {
	if v := cnf.Server.MaxBodyBytes; v < 0 {
		return errNegativeDefault("[server].max_body_bytes", v, "", DefaultMaxBodyBytes)
	}
	if v := cnf.Server.ShutdownTimeoutSeconds; v < 0 {
		return errNegativeDefault("[server].shutdown_timeout", int64(v), unitSeconds, DefaultShutdownTimeoutSeconds)
	}
	if v := cnf.Server.OpenAPI.Idempotency.WindowSeconds; v < 0 {
		return errNegativeDefault("[server.openapi.idempotency].window_seconds", int64(v), unitSeconds, DefaultIdempotencyWindowSeconds)
	}
	if v := cnf.App.AccessTokenTTL; v < 0 {
		return errNegativeDefault("[app].access_token_ttl", int64(v), unitSeconds, DefaultAccessTokenTTLSeconds)
	}
	// 远程配置轮询间隔：指针区分未配置（nil）与显式 0（关闭轮询）
	if v := cnf.App.ConfigPollInterval; v != nil && *v < 0 {
		return xerror.Errorf("[app].config_poll_interval 非法取值 %d（合法：>=0 的整数秒；0 = 关闭；缺省 %d）", *v, DefaultConfigPollIntervalSeconds)
	}
	// 机器 ID 带上界：此前要到启动期 InitIDGen 才报，解析期即报
	if v := cnf.App.IDGenWorkerID; v < 0 || v > MaxIDGenWorkerID {
		return xerror.Errorf("[app].idgen_worker_id 非法取值 %d（合法：0-%d 的整数；0 = 单进程形态）", v, MaxIDGenWorkerID)
	}
	// 采样率越界报错而非静默收敛：写错的小数位不该被悄悄截成 0 或 1；
	// NaN 对 <0 与 >1 两个比较皆为假、不拦即静默全丢弃，故单独点名
	if r := cnf.App.Trace.SampleRatio; r < 0 || r > 1 || math.IsNaN(r) {
		return xerror.Errorf("[app.trace].sample_ratio 非法取值 %v（合法：0-1；0 = 全丢弃）", r)
	}

	// 用户端/管理端同构段：登录限流限额与会话库号。会话库号不设上界——Redis
	// 库号上界随服务端 databases 配置，钉死会拦自定义部署
	for _, port := range []struct {
		name           string
		conf           httpServerConfig
		sessionRedisDB int64
	}{
		{"user", cnf.Server.User, DefaultUserSessionRedisDB},
		{"admin", cnf.Server.Admin, DefaultAdminSessionRedisDB},
	} {
		if v := port.conf.RateLimit.IPPerMinute; v < 0 {
			return errNegativeDefault(fmt.Sprintf("[server.%s.rate_limit].ip_per_minute", port.name), v, "", DefaultLoginRateIPPerMinute)
		}
		if v := port.conf.RateLimit.AccountPerMinute; v < 0 {
			return errNegativeDefault(fmt.Sprintf("[server.%s.rate_limit].account_per_minute", port.name), v, "", DefaultLoginRateAccountPerMinute)
		}
		if v := port.conf.Session.DB; v < 0 {
			return errNegativeDefault(fmt.Sprintf("[server.%s.session].db", port.name), int64(v), "", port.sessionRedisDB)
		}
	}

	// 三端口 HTTP 缓存段：缓存库号、段级缺省时长、规则级时长（数组元素按下标
	// 定位并带 path——下标本身不足以在配置文件里定位）
	for _, port := range []struct {
		name  string
		cache HTTPCacheConfig
	}{
		{"user", cnf.Server.User.Cache},
		{"admin", cnf.Server.Admin.Cache},
		{"openapi", cnf.Server.OpenAPI.Cache},
	} {
		if v := port.cache.DB; v < 0 {
			return errNegativeZero(fmt.Sprintf("[server.%s.cache].db", port.name), int64(v), "", "Redis 缺省库")
		}
		if v := port.cache.DefaultTTL; v < 0 {
			return errNegativeDefault(fmt.Sprintf("[server.%s.cache].default_ttl", port.name), int64(v), unitSeconds, DefaultHTTPCacheTTLSeconds)
		}
		for i, rule := range port.cache.Rules {
			if rule.TTL < 0 {
				return xerror.Errorf("[server.%s.cache.rules[%d]].ttl 非法取值 %d（合法：>=0 的整数秒；0 = 取段级 default_ttl（缺省 %d））——规则 path %q",
					port.name, i, rule.TTL, DefaultHTTPCacheTTLSeconds, rule.Path)
			}
		}
	}

	// 定时任务超时：指针区分未配置（nil）与显式 0（关闭）
	if cnf.Job.Timeout != nil && *cnf.Job.Timeout < 0 {
		return xerror.Errorf("[job].timeout 非法取值 %d（合法：>=0 的整数秒，0 = 关闭；缺省 %d）", *cnf.Job.Timeout, int64(DefaultJobTimeout/time.Second))
	}

	// Redis 库号：0 即 0 号库，负数报错，不设上界（理由同会话库号）
	for _, db := range []struct {
		key string
		v   int
	}{
		{"[data.redis].db", cnf.Data.Redis.DB},
		{"[data.cache.redis].db", cnf.Data.Cache.Redis.DB},
		{"[data.locker.redis].db", cnf.Data.Locker.Redis.DB},
		{"[consumer.redis].db", cnf.Consumer.Redis.DB},
		{"[producer.redis].db", cnf.Producer.Redis.DB},
	} {
		if db.v < 0 {
			return errNegativeZero(db.key, int64(db.v), "", "Redis 缺省库")
		}
	}
	return nil
}

// validatePool 连接池三键的数值口径：0 = 驱动缺省（database/sql 自身缺省，不设
// 常量），负数报错；文案按连接名定位——数组元素没有稳定的配置键，下标随增删
// 漂移。只在持久存储启用时由 validate 的连接名循环调用（同门控）。
func (conn dBConnectConfig) validatePool() error {
	section := "[data.persistent.connects." + conn.Name + "]"
	if conn.MaxIdle < 0 {
		return errNegativeZero(section+".max_idle", int64(conn.MaxIdle), "", "驱动缺省")
	}
	if conn.MaxOpen < 0 {
		return errNegativeZero(section+".max_open", int64(conn.MaxOpen), "", "驱动缺省")
	}
	if conn.MaxLifeTime < 0 {
		return errNegativeZero(section+".max_life_time", int64(conn.MaxLifeTime), unitSeconds, "驱动缺省")
	}
	return nil
}

// unitSeconds 以秒计的键在报错文案里的单位后缀（「整数秒」）。
const unitSeconds = "秒"

// errNegativeDefault 缺省型数值键（0 = 取缺省 def）的负数报错文案。
func errNegativeDefault(key string, value int64, unit string, def int64) error {
	return xerror.Errorf("%s 非法取值 %d（合法：>=0 的整数%s；0 = 取缺省 %d）", key, value, unit, def)
}

// errNegativeZero 合法零型数值键（0 自带语义 zero）的负数报错文案。两者与
// [job].timeout 既有文案同款：点名键、实际取值、合法范围与 0 的语义；unit 为
// 单位后缀（「秒」或空 = 无单位计数）。
func errNegativeZero(key string, value int64, unit, zero string) error {
	return xerror.Errorf("%s 非法取值 %d（合法：>=0 的整数%s；0 = %s）", key, value, unit, zero)
}

const exampleConfigFilename = "config.example.toml" // APP 配置样例文件

// pubkeyIgnoredWarning 本地路径（显式或缺省路径）配公钥时的忽略告警：本地
// 文件不经传输、无签名可验，公钥写了不生效须让人看见。
func pubkeyIgnoredWarning() Warning {
	return Warning{Message: "-conf-pubkey ignored: config is a local path"}
}

// GetConfigFilename 解析主配置文件名为本地落盘路径。显式本地路径快速
// 返回（remote=nil，零副作用：不建目录、不落盘）；空文件名解析缺省路径
// storage/config/config.toml（缺席即报错）——两条本地路径上公钥都不参与
// （不经传输、无签名可验），公钥非零即出 ignored 告警；远程 URL 首拉落盘到
// 同一路径并返回远程源实例（供运行期拉取），告警（明文 http 放行、验签关闭）
// 由调用方在日志器就位后输出——解析先于日志初始化。报错时不返回告警。
func GetConfigFilename(filename string, opts RemoteOptions) (localPath string, remote *Remote, warnings []Warning, err error) {
	// 快速路径：显式本地路径直接返回，零副作用（不建目录、不落盘）。
	// 历史缺陷：无条件先执行 storage.Disk("config").Path() 触发 MkdirAll，
	// 纯查询也会在 CWD 下建出 storage/config。
	if len(filename) > 0 &&
		!strings.HasPrefix(filename, "https://") && !strings.HasPrefix(filename, "http://") {
		if opts.PubKey != "" {
			// 本地文件不经传输、无签名可验：公钥不参与，但写了不生效须让人看见
			warnings = append(warnings, pubkeyIgnoredWarning())
		}
		return filename, nil, warnings, nil
	}

	cnfPath := storage.Disk("config")
	basePath, err := cnfPath.Path()
	if err != nil {
		return "", nil, nil, xerror.Wrap(err, "get config path failed")
	}
	exampleFilename := path.Join(basePath, exampleConfigFilename)
	localFilename := strings.ReplaceAll(exampleFilename, ".example.", ".")
	if len(filename) == 0 {
		if fsutil.Exist(localFilename) {
			// 缺省路径同样是本地文件：公钥不参与，与显式本地路径快速路径同口径
			if opts.PubKey != "" {
				warnings = append(warnings, pubkeyIgnoredWarning())
			}
			return localFilename, nil, warnings, nil
		}

		// 缺配置 fail-loud：不自动复制 example（静默起步会让密钥、环境标识
		// 等关键项全部落在模板缺省值上），报错并指明新建项目与手工起步两条路
		return "", nil, nil, xerror.Errorf("配置文件 %s 不存在。新建项目请用 mooth init；手工起步：cp storage/config/config.example.toml storage/config/config.toml，在同目录 .env 设置 SECRET（或用 -env-file 指定），并以 -env=local 启动；也可用 -conf=<路径> 指定配置文件。", localFilename)
	}

	// 远程源：仅 https（http 须显式放行）、可选 ed25519 签名校验、原子落盘；
	// 验签或拉取失败即报错，本地文件保持原样
	remote, warnings, err = NewRemote(filename, localFilename, opts)
	if err != nil {
		return "", nil, nil, err
	}
	if _, err := remote.Pull(context.Background()); err != nil {
		return "", nil, nil, err
	}
	return localFilename, remote, warnings, nil
}
