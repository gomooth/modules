package helper

import "server-api/internal/config"

// ModuleConfig account 模块私有段（[modules.account]）声明式结构体（Register
// 相位登记）；面壳挂载期读——[modules.*] 整段不可热，改后需重启。
type ModuleConfig struct {
	OIDC OIDCConfig `toml:"oidc"`
}

// OIDCConfig OIDC 统一身份认证登录域（[modules.account.oidc]）。
type OIDCConfig struct {
	// Enabled 启动态门控（缺省 false）：关闭态管理端不挂 /oidc 路由、不登记
	// 回调内容协商豁免；两张 OIDC 表仍随 auto_migrate 基线建立。
	Enabled bool `toml:"enabled"`
}

// OIDCEnabled 读 OIDC 域门控开关：段缺席 / 未登记结构体（Config nil）/ 解析值
// false 三态均为 false（未配置不是错误，模块自备缺省关）。
func OIDCEnabled() bool {
	cfg, ok := config.Module[ModuleConfig]("account")
	return ok && cfg.OIDC.Enabled
}
