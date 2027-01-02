// Package ecode audit 模块私有错误码（号段 12xxx）。
// 通用 100xx/101xx 见 shared/ecode；本模块码从 12001 起递增。
package ecode

import (
	"net/http"

	"github.com/gomooth/xerror/xcode"
)

// NOTE: 模块业务错误码（12xxx 段，文案登记进模块 langs/）

var (
	AuditInternalError = xcode.NewWithMessage(12001, "audit 模块内部错误")
	AuditExportTooMany = xcode.NewWithHTTPStatus(12002, http.StatusBadRequest, "导出记录数超过上限（10000 条），请缩小筛选范围后重试")
)
