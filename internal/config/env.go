package config

import (
	"strings"
)

// EnvKind 环境标识归类（[app].env 的取值经 EnvClass 归一化后的结果）。
type EnvKind string

const (
	EnvUnrecognized EnvKind = "unrecognized" // 未配置、空串或不在合法取值表内；一律按生产形态处理
	EnvProd         EnvKind = "prod"
	EnvLocal        EnvKind = "local"
	EnvTest         EnvKind = "test"
)

// knownEnvs 环境标识合法取值表（键为小写，查询前先归一化大小写）——
// 单一权威：环境判定（internal/global/env.go）与启动校验（本包 validate
// 的出厂密钥拦截）共用，别处不得另抄取值集合。
var knownEnvs = map[string]EnvKind{"prod": EnvProd, "production": EnvProd, "local": EnvLocal, "localhost": EnvLocal, "test": EnvTest, "qa": EnvTest}

// EnvClass 取值大小写不敏感归一化后查合法取值表；不在表内返回
// EnvUnrecognized。
func EnvClass(env string) EnvKind {
	if kind, ok := knownEnvs[strings.ToLower(env)]; ok {
		return kind
	}
	return EnvUnrecognized
}

// ProdForm 是否按生产形态处理：只有显式识别为本地或测试才不是生产形态，
// 未识别取值不得落入非生产的宽松分支（跨域全放行、出厂密钥放行等）。
func (k EnvKind) ProdForm() bool {
	return k == EnvProd || k == EnvUnrecognized
}
