// Package ecode example 模块私有错误码（ ，号段 14xxx）。
// 通用 100xx/101xx 见 shared/ecode；本模块码从 14001 起递增。
package ecode

import "github.com/gomooth/xerror/xcode"

// NOTE: 模块业务错误码（14xxx 段，文案登记进模块 langs/）
// 下方首个码为号段锚样例：演示 xcode 形态与 langs 联动位；首个真实业务码
// 出现时可改名复用或删除本行（保留 NOTE 锚）。
var ExampleInternalError = xcode.NewWithMessage(14001, "示例模块文案")
