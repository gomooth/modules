package global

import (
	"server-api/internal/config"
)

// env 环境标识判定（读 [app].env 配置值，合法取值表见 config.EnvClass）：
// 未识别的取值（未配置、拼错）按生产形态处理——只有显式的本地与测试
// 才是非生产。
type env struct {
}

func Env() *env {
	return &env{}
}

func (e *env) IsProd() bool {
	return config.EnvClass(config.Current().App.Env).ProdForm()
}

func (e *env) IsLocal() bool {
	return config.EnvClass(config.Current().App.Env) == config.EnvLocal
}

func (e *env) IsTest() bool {
	return config.EnvClass(config.Current().App.Env) == config.EnvTest
}
