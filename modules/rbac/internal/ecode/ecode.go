// Package ecode rbac 模块私有错误码（ ，号段 13xxx）。
// 通用 3xxx/4xxx 见 shared/ecode；本模块码从 13001 起递增。
package ecode

import "github.com/gomooth/xerror/xcode"

// NOTE: 模块业务错误码（13xxx 段，文案登记进模块 langs/）
// 下方首个码为号段锚样例：演示 xcode 形态与 langs 联动位；首个真实业务码
// 出现时可改名复用或删除本行（保留 NOTE 锚）。
var RbacInternalError = xcode.NewWithMessage(13001, "rbac 模块内部错误")
