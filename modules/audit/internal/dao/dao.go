// Package dao audit 模块数据访问：经平台 database manager 取句柄，
// 模块声明用哪个连接（默认 platform，配置段可换）。
package dao

import "server-api/internal/config"

// DBName 模块使用的数据库连接名（[modules.audit].db_connect，默认 platform）。
func DBName() string {
	if m, ok := config.Current().Modules["audit"]; ok && m.DBConnect != "" {
		return m.DBConnect
	}
	return "platform"
}

// NOTE: 查询方法在此实现（被 internal/service/<face> 与 core 消费；面不得直连 DAO）
