// Package admin example 模块管理端的适配服务（能力包）：
// 只被 adminapi import；能力包互不依赖（守护测试 R3）；
// scope 由边缘构造（面鉴权上下文 → core scope），本包不持有领域状态。
// 两面仅字段视图不同时按 删除本包、面直调 core。
package admin

// NOTE: 能力差异（能不能审、能看多大）在此实现；字段差异留在面的 DTO
