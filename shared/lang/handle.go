package lang

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/eko/gocache/lib/v4/store"
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"
	"github.com/gomooth/xerror/xcode"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"golang.org/x/text/language"

	"server-api/internal/global"
)

var single singleflight.Group

var supportedLanguages = make([]language.Tag, 0)

// langMatcherEntry matcher 缓存条目：src 为构建时的 supported 快照
// （以切片 header 等价判缓存有效）。
type langMatcherEntry struct {
	src []language.Tag
	m   language.Matcher
}

// matcherCache 语言 matcher 缓存。NewMatcher 每次调用都重建索引 map
// 与 supported 表——normalizeTag/detectLanguage 是每请求/每错误翻译
// 路径的重复分配热点，缓存后稳态（Init 定型）恒命中零分配；matcher
// 为只读结构，缓存写入经 atomic（Load 无锁并发安全）。
var matcherCache atomic.Pointer[langMatcherEntry]

// matcherFor 取 supported 集合的 matcher（缓存复用）。以切片 header
// 等价判缓存有效性：supportedLanguages 的可观测变更必经重新赋值发生
// （Init 终态经 Unique 返回新底层数组、测试直改为新字面量），header
// 等价即内容等价。并发未命中各自构建、后写覆盖——同输入的构建结果
// 等价，无正确性影响。
func matcherFor(supported []language.Tag) language.Matcher {
	if e := matcherCache.Load(); e != nil && sameTagSlice(e.src, supported) {
		return e.m
	}
	m := language.NewMatcher(supported)
	matcherCache.Store(&langMatcherEntry{src: supported, m: m})
	return m
}

// sameTagSlice 报告两切片是否同底层数组同长度（header 等价即元素
// 一致）。缓存条目指向的数组此后无原位改写：append 会变长度（触发
// 重建），Init 内的 sort 与 zh-CN 换位发生在 matcher 构建之前。
func sameTagSlice(a, b []language.Tag) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	return &a[0] == &b[0]
}

const (
	msgKeyFormat = "lang:%s:%d"
)

func getMsgKey(language language.Tag, code int) string {
	return fmt.Sprintf(msgKeyFormat, language.String(), code)
}

// Handler 返回支持语言与错误消息处理器（pkg restful v0.4.0 契约：ctx 首参
// ——请求链路随错误翻译传入，缓存查询挂请求 span）。
func Handler() ([]language.Tag, func(ctx context.Context, code int, lang language.Tag) string) {
	return supportedLanguages, langHandle()
}

// normalizeTag 语言 tag 归一：零值/und 兜底 language.Chinese，再经
// supported 的 matcher 归一到写入侧精确形态（如 zh → zh-CN）——查询
// 键空间与写入侧（langs 文件名解析）一致，restful 闭包、Content 与
// 直调方共用。Match 返回的 best 可能携带 region 偏好扩展（如 zh-TW
// 匹配出 zh-CN-u-rg-twzzzz），getMsgKey 用扩展形态即 miss——以 Match
// 的索引回查 supported 原值取干净形态。supported 未初始化（Init 前
// 的防御调用）时 Chinese 兜底后原样返回（无 matcher 可归一，不 panic）。
// 注：restful 链路无语言头时在其 detectLanguage 处短路返回内建文案
// （v0.7.2），不会进入本函数——und 分支服务于直调与未来启用
// WithResponseDefaultLanguage 的场景。
func normalizeTag(tag language.Tag) language.Tag {
	if tag == language.Und {
		tag = language.Chinese
	}
	supported := supportedLanguages
	if len(supported) == 0 {
		return tag
	}
	_, idx, _ := matcherFor(supported).Match(tag)
	return supported[idx]
}

// langHandle 返回消息查询闭包。ctx 由调用方传入（请求链路）；
// singleflight 以 (lang, code) 消息键合并——并发同键共取一次，异键不串
// 台（合并期间用首个请求的 ctx，缓存取文案语义无损）。入口 tag 归一
// （normalizeTag）——同码异形态 tag（zh/zh-CN/und）归一后共取一次。
// 读命中即续期（滑动过期）：重 Set 同值刷回长 TTL——活键保活、孤儿键
// TTL 后自然死；续期失败仅告警，不阻文案返回（尽力而为）。
func langHandle() func(ctx context.Context, code int, lang language.Tag) string {
	return func(ctx context.Context, code int, lang language.Tag) string {
		lang = normalizeTag(lang)
		v, err, _ := single.Do(getMsgKey(lang, code), func() (any, error) {
			cacheManager, err := global.StringCacheManager()
			if nil != err {
				slog.WarnContext(ctx, "get Cache Manager failed", "lang", lang, "code", code, "err", err)
				return "", nil
			}
			key := getMsgKey(lang, code)
			val, err := cacheManager.Get(ctx, key)
			if err == nil && len(val) > 0 {
				// WithoutCancel 脱离请求取消（续期不随请求结束中断）、保 trace 链
				if reErr := cacheManager.Set(context.WithoutCancel(ctx), key, val,
					store.WithTags([]string{"lang", lang.String()}),
					store.WithExpiration(langCacheTTL)); reErr != nil {
					slog.WarnContext(ctx, "renew lang cache failed", "lang", lang, "code", code, "err", reErr)
				}
			}
			return val, err
		})

		if nil != err {
			if !errors.Is(err, redis.Nil) {
				slog.ErrorContext(ctx, "get lang failed", "lang", lang, "err", err)
			}
			return ""
		}

		return v.(string)
	}
}

// Content 获得语言包对应文字
// 请求头中必须包含 `Accept-Language` 才可以
func Content(ctx context.Context, code xcode.XCode) string {
	gtx, ok := ctx.(*gin.Context)
	if !ok {
		slog.ErrorContext(ctx, "parse header failed in lang.Content")
		return ""
	}

	lang := detectLanguage(gtx)
	msg := langHandle()(ctx, code.Code(), lang)
	if len(msg) == 0 {
		return code.String()
	}
	return msg
}

func detectLanguage(ctx *gin.Context) language.Tag {
	supported := supportedLanguages
	if len(supported) == 0 {
		return language.Chinese
	}

	lang := ctx.GetHeader(restful.LangHeaderKey)
	if len(lang) == 0 {
		return language.Chinese
	}

	tags, _, err := language.ParseAcceptLanguage(lang)
	if err != nil || len(tags) == 0 {
		return language.Chinese
	}

	// 匹配支持的语言。Match 返回的 best 可能携带 region 偏好扩展
	// （如 zh-TW 匹配出 zh-CN-u-rg-twzzzz）——与 normalizeTag 同款以
	// 索引回查 supported 干净形态（本函数输出再经 langHandle 入口归一
	// 双保险，键空间恒写入侧形态）。
	_, idx, _ := matcherFor(supported).Match(tags...)
	return supported[idx]
}
