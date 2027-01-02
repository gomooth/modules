package config

// defaultModuleDBConnect 模块未配置 db_connect 时的数据库连接名（平台默认连接）。
const defaultModuleDBConnect = "platform"

// defaultModuleRedisConnect 模块未配置 redis_connect 时的 Redis 连接名（平台
// 默认 Redis 连接）。
const defaultModuleRedisConnect = "default"

// ModuleDBConnect 模块数据库连接名（[modules.<module>].db_connect）：模块段
// 存在且键已配置返回配置值，段缺席或键未配置回落 "platform"。返回的是
// [data.persistent.connects] 里的连接名，连接到实例的解析随各自持久化入口。
func (c *ProjectConfig) ModuleDBConnect(module string) string {
	if mc, ok := c.Modules[module]; ok && mc.DBConnect != "" {
		return mc.DBConnect
	}
	return defaultModuleDBConnect
}

// ModuleRedisConnect 模块 Redis 连接名（[modules.<module>].redis_connect）：
// 回落语义同 ModuleDBConnect，缺省连接名 "default"。
func (c *ProjectConfig) ModuleRedisConnect(module string) string {
	if mc, ok := c.Modules[module]; ok && mc.RedisConnect != "" {
		return mc.RedisConnect
	}
	return defaultModuleRedisConnect
}
