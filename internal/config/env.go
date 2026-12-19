package config

import (
	"os"
	"sort"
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

// KnownEnvValues 环境标识合法取值表的全部取值（字母序，返回副本）——供
// `-env` 帮助文案等处对拍，别处不得另抄取值集合。
func KnownEnvValues() []string {
	values := make([]string, 0, len(knownEnvs))
	for value := range knownEnvs {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

// ProdForm 是否按生产形态处理：只有显式识别为本地或测试才不是生产形态，
// 未识别取值不得落入非生产的宽松分支（跨域全放行、出厂密钥放行等）。
func (k EnvKind) ProdForm() bool {
	return k == EnvProd || k == EnvUnrecognized
}

// 环境变量覆盖的前缀约定：覆盖变量形如 <前缀>_<后缀>。前缀经
// QST_ENV_PREFIX 指定（trim 后非空生效），未指定取缺省 QST——克隆项目可
// 保留自有品牌的变量名（如 DEPLOYX_SECRET），同机多实例也不互扰。
const (
	// defaultEnvPrefix 缺省前缀（QST_ENV_PREFIX 未设置或为空白时生效）
	defaultEnvPrefix = "QST"
	// envPrefixSelector 前缀选择变量名（固定名，自身不带前缀）
	envPrefixSelector = "QST_ENV_PREFIX"
)

// EnvSuffixAppEnv 环境标识覆盖变量的后缀名（拼接在前缀之后，完整变量名经
// EnvKey 生成）——环境标识的启动期环境变量输入即 <前缀>_APP_ENV。
const EnvSuffixAppEnv = "APP_ENV"

// envPrefix 取当前覆盖前缀：QST_ENV_PREFIX 去首尾空白，空白（未设置或纯
// 空白）回退缺省 QST。每次调用读取——热重载走同一入口，前缀改后同样生效。
func envPrefix() string {
	p := strings.TrimSpace(os.Getenv(envPrefixSelector))
	if p == "" {
		return defaultEnvPrefix
	}
	return p
}

// EnvKey 拼完整覆盖变量名：<前缀>_<后缀>。
func EnvKey(suffix string) string {
	return envPrefix() + "_" + suffix
}

// EnvResolution 启动期环境标识的解析结果：Value 为命中值（已去首尾空白），
// Kind 为归类，Source 记命中来源（"flag"/"env"/"dotenv"/"file"/"none"）。
type EnvResolution struct {
	Value  string
	Kind   EnvKind
	Source string
}

// ResolveStartupEnv 按三级优先级解析环境标识：启动旗标 > <前缀>_APP_ENV 环境
// 变量 > 配置文件 [app].env。各入参去首尾空白后非空即命中，按序取首个命中；
// 全部落空时 Source 为 "none"、Kind 为 EnvUnrecognized（按生产形态处理）。
// 纯函数：不读进程环境，环境变量的取值由调用方经 EnvKey(EnvSuffixAppEnv)
// 读取后传入。.env 的 <前缀>_APP_ENV 一级位于环境变量之后、配置文件之前，
// 由 Load 在本函数落空后补入。
func ResolveStartupEnv(flagVal, prefixEnvVal, fileVal string) EnvResolution {
	for _, cand := range []struct {
		source string
		value  string
	}{
		{"flag", flagVal},
		{"env", prefixEnvVal},
		{"file", fileVal},
	} {
		v := strings.TrimSpace(cand.value)
		if v != "" {
			return EnvResolution{Value: v, Kind: EnvClass(v), Source: cand.source}
		}
	}
	return EnvResolution{Kind: EnvUnrecognized, Source: "none"}
}

// Profile 返回环境档位名（加载链的 profile 选择用）：识别为生产/本地/测试
// 分别返回 prod/local/test，未识别返回空串。
func (r EnvResolution) Profile() string {
	switch r.Kind {
	case EnvProd:
		return "prod"
	case EnvLocal:
		return "local"
	case EnvTest:
		return "test"
	default:
		return ""
	}
}
