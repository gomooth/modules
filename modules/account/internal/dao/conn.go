package dao

import (
	"server-api/internal/config"
)

// DBName 模块使用的数据库连接名（[modules.account].db_connect，默认 platform）。
func DBName() string {
	if m, ok := config.Current().Modules["account"]; ok && m.DBConnect != "" {
		return m.DBConnect
	}
	return "platform"
}
