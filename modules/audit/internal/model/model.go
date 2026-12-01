// Package model audit 模块数据模型（表所有权归本模块）：
// 关联仅存 id 软引用（迁移禁建外键）；索引一律 gorm 自动命名。
package model

// NOTE: 模型在此声明，随后登记进 migrate.go 的 tables（模型即 DDL 权威）
