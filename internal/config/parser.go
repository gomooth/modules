package config

import (
	"log/slog"
	"os"
	"path"
	"strings"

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

// ParseConfig 解析配置
func ParseConfig(content []byte) (*ProjectConfig, error) {
	var cfg ProjectConfig
	md, err := toml.Decode(string(content), &cfg)
	if nil != err {
		return nil, err
	}

	collectModuleExtras(content, md, &cfg)

	if err := cfg.validate(); nil != err {
		return nil, err
	}

	return &cfg, nil
}

// validate 校验配置项的合法性与唯一性约束。
func (cnf *ProjectConfig) validate() error {
	// 会话形态取值校验（空=缺省 stateless；改后需重启）
	switch cnf.App.SessionMode {
	case "", "stateless", "stateful":
	default:
		return xerror.Errorf("[app].session_mode 非法取值 %q（合法：stateless=无状态+refresh token / stateful=有状态滑动过期；缺省 stateless，改后需重启）", cnf.App.SessionMode)
	}

	// 生产环境出厂默认密钥拦截（默认值随模板仓公开，prod 不换 secret 即
	// 可伪造 JWT；非 prod 不拦——开箱即用。prod 判定与 global/env.go 同源：
	// 两值口径 + 大小写不敏感）
	if env := strings.ToLower(cnf.App.Env); env == "prod" || env == "production" {
		if cnf.App.Secret == DefaultExampleSecret {
			return xerror.Errorf("[app].secret 为出厂默认值——生产环境必须更换（默认值随模板公开，未更换即可伪造凭证）")
		}
	}

	// 链路采样率缺省零值显式告警（sample_ratio 缺省 0.0=全丢弃——enabled
	// 漏配 ratio 即静默无 span，排障盲区；不报错：保留理论上有意全丢的场景）
	if cnf.App.Trace.Enabled && cnf.App.Trace.SampleRatio <= 0 {
		slog.Warn("[app.trace] enabled but sample_ratio unset (0.0) — all spans dropped; set sample_ratio = 1.0 to sample all")
	}

	// 端口隔离模式取值校验（遍历 serverIsolation 登记表——新端口随登记自动
	// 纳入校验；先于持久化守卫：storage 禁用态也必须报非法值，守卫提前返回
	// 会让本校验静默失效——校验落位陷阱用例见 parser_test）
	for _, port := range IsolationPorts() {
		if mode, _ := ServerIsolation(cnf, port); mode != "path" && mode != "domain" {
			return xerror.Errorf("[server.%s].isolation 非法取值 %q（合法：path=目录隔离 / domain=域名隔离；缺省 admin/user=path、openapi=domain，改后需重启）", port, mode)
		}
	}

	// 持久存储未启用时跳过连接校验
	if !cnf.Data.Persistent.Enabled {
		return nil
	}

	// 数据库连接名唯一且非空
	seen := make(map[string]bool)
	for _, conn := range cnf.Data.Persistent.Connects {
		if conn.Name == "" {
			return xerror.New("database connect name is empty")
		}
		if seen[conn.Name] {
			return xerror.Errorf("database connect name duplicated: %s", conn.Name)
		}
		seen[conn.Name] = true
	}
	return nil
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
