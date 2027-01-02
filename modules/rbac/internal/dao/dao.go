// Package dao rbac 模块数据访问：经平台 database manager 取句柄，
// 模块声明用哪个连接（默认 platform，配置段可换）。
package dao

import "server-api/internal/config"

// DBName 模块使用的数据库连接名（[modules.rbac].db_connect，默认 platform；
// 解析委托平台 ModuleDBConnect，回落值单一来源）。
func DBName() string {
	return config.Current().ModuleDBConnect("rbac")
}

// NOTE: 查询方法在此实现（被 internal/service/<face> 与 core 消费；面不得直连 DAO）
