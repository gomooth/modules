package lang

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/eko/gocache/lib/v4/cache"
	"github.com/eko/gocache/lib/v4/store"
	"github.com/gomooth/utils/sliceutil"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"golang.org/x/text/language"

	"server-api/internal/global"
	"server-api/internal/store/langstore"
)

// langCacheTTL 词条缓存键 TTL（30 天档）。键卫生机制：读命中续期
// （handle.go 滑动过期）、起服/重载全量重置——活键保活，孤儿键（权威
// 源已删、无人续期）TTL 后自然死。冷键（30 天零访问零重载零重启）过期
// 后 miss 显示码本身，重载或部署即恢复。
const langCacheTTL = 30 * 24 * time.Hour

// Init 词条缓存初始化：发现支持语言全集、清旧缓存、装本地文件与 DB 词条。
func Init(ctx context.Context) error {
	if !global.Config().Data.Cache.Enabled {
		slog.WarnContext(ctx, "lang init skip, because cache is disabled")
		return nil
	}

	cacheManager, err := global.StringCacheManager()
	if nil != err {
		return xerror.Wrap(err, "get cache manager failed")
	}

	// 清空旧缓存：先发现支持语言全集，再全点名，之后才写入（发现 →
	// 清空 → 写入）。写入侧每键挂双 tag（["lang", "<language>"]），只点
	// "lang" 会留下 gocache_tag_<language> 集合键 30 天残留（数据键虽已
	// 清，tag 键与悬空成员引用要等 TTL）——发现必须先于清空：
	// per-language tag 键名依赖语言集，Init 时尚未写入，靠轻量预扫补齐
	// 点名集合。退役语言残留（Redis 有、发现集无，点不了名）不扫删：
	// 孤儿 tag 键无人续期，TTL 后自然死（键卫生设计语义）。
	langs, err := discoverLanguages(ctx)
	if nil != err {
		return err
	}
	// Invalidate 尽力而为（语义与改造前一致）：失败不炸 Init
	_ = invalidateLangCache(ctx, cacheManager, langs)

	// 先缓存本地文件
	if err := initForLocal(ctx, cacheManager); nil != err {
		return err
	}

	// 再使用 db 覆盖
	if err := initForMysql(ctx, cacheManager); nil != err {
		return err
	}

	// 去重 + 确定性排序（map 迭代序随机会使 matcher 无匹配兜底语言随启动
	// 轮换）；默认语言 zh-CN 置首——无匹配请求的兜底与 und→Chinese 语义一致
	supportedLanguages = sliceutil.Unique(supportedLanguages)
	sort.Slice(supportedLanguages, func(i, j int) bool {
		return supportedLanguages[i].String() < supportedLanguages[j].String()
	})
	for i, tag := range supportedLanguages {
		if tag.String() == "zh-CN" && i != 0 {
			supportedLanguages[0], supportedLanguages[i] = supportedLanguages[i], supportedLanguages[0]
			break
		}
	}

	// 终态定型后 matcher 一次构建入缓存（归一/检测路径复用，稳态零
	// 分配；切片此后重装时 matcherFor 自判失效重建）
	matcherFor(supportedLanguages)

	return nil
}

// discoverLanguages 轻量预扫支持语言全集（写入与清空前发现，不读词条
// 内容、不写缓存）：文件侧复用 initForLocal 的两源（通用词条目录 +
// 模块 langs）取 base 名；DB 侧经 langstore 单列去重查询
// （Persistent.Enabled 门控，禁用时跳过 DB 侧不报错——与 initForMysql
// 同款）。language.Parse 失败跳过不报错（坏文件名容错，与 initForLocal
// 同款）；统一取 tag.String() 形态，与写入侧 tag 键空间一致。
func discoverLanguages(ctx context.Context) ([]string, error) {
	langs := make([]string, 0, 8)

	files := langFilesAt("shared/lang/langs")
	files = append(files, langFilesUnder("modules")...)
	for _, file := range files {
		name := filepath.Base(file[:len(file)-5]) // 移除 .json
		tag, err := language.Parse(name)
		if err != nil {
			continue
		}
		langs = append(langs, tag.String())
	}

	if global.Config().Data.Persistent.Enabled {
		db, err := global.Database().Get("platform")
		if nil != err {
			return nil, xerror.Wrap(err, "get db for lang discovery failed")
		}

		dbLangs, err := langstore.DistinctLangs(ctx, db)
		if nil != err {
			return nil, xerror.Wrap(err, "lang discovery from db failed")
		}
		for _, dbLang := range dbLangs {
			tag, err := language.Parse(dbLang)
			if err != nil {
				continue
			}
			langs = append(langs, tag.String())
		}
	}

	return sliceutil.Unique(langs), nil
}

// invalidateLangCache 清空词条缓存：点名集合 = 通用 tag "lang" + 全部
// 支持语言（写入侧双 tag 形态的完备点名）。返回 error 供测试断言；
// Init 调用侧尽力而为（`_ =`，失败不炸启动——与改造前语义一致）。
func invalidateLangCache(ctx context.Context, cacheManager *cache.Cache[string], langs []string) error {
	tags := make([]string, 0, len(langs)+1)
	tags = append(tags, "lang")
	tags = append(tags, langs...)
	return cacheManager.Invalidate(ctx, store.WithInvalidateTags(tags))
}

func initForMysql(ctx context.Context, cacheManager *cache.Cache[string]) error {
	if !global.Config().Data.Persistent.Enabled {
		slog.DebugContext(ctx, "lang init for mysql, but database disabled, skip")
		return nil
	}

	db, err := global.Database().Get("platform")
	if nil != err {
		return xerror.Wrap(err, "get db for lang init failed")
	}

	// 持久化经 langstore 设施（shared 层零 gorm，分页收在 store 内）
	records, err := langstore.LoadAll(ctx, db)
	if nil != err {
		return xerror.Wrap(err, "lang load from db failed")
	}

	supportedSet := map[language.Tag]struct{}{}
	for _, record := range records {
		tag, err := language.Parse(record.Lang)
		if err != nil {
			tag = language.English
		}

		supportedSet[tag] = struct{}{}

		key := getMsgKey(tag, record.Code)

		if err := cacheManager.Set(ctx, key, record.Content,
			store.WithTags([]string{"lang", tag.String()}),
			store.WithExpiration(langCacheTTL),
		); err != nil {
			return xerror.Wrapf(err, "lang set failed: lang=%s, code=%d, msg=%s", tag, record.Code, record.Content)
		}
	}
	for tag := range supportedSet {
		supportedLanguages = append(supportedLanguages, tag)
	}

	return nil
}

func initForLocal(ctx context.Context, cacheManager *cache.Cache[string]) error {
	// 本地词条两源：通用词条（shared/lang/langs，随码权威 msg.go 走）
	// + 模块词条（modules/<m>/langs，文案随模块走，删模块连文案删干净）
	files := langFilesAt("shared/lang/langs")
	files = append(files, langFilesUnder("modules")...)
	// 空发现=相对路径未命中（非根目录启动等）——词条将全部丢失，显式
	// 告警（曾静默空集：全请求回退默认文案难排查）
	if len(files) == 0 {
		slog.Warn("lang files not found (expect run from project root)", "shared", "shared/lang/langs", "modules", "modules")
	}

	supportedSet := map[language.Tag]struct{}{}
	for _, file := range files {
		lang := filepath.Base(file[:len(file)-5]) // 移除 .json
		tag, err := language.Parse(lang)
		if err != nil {
			continue
		}

		supportedSet[tag] = struct{}{}

		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}

		var contents map[string]string
		if err := json.Unmarshal(data, &contents); err != nil {
			return err
		}

		for codeStr, msg := range contents {
			code := valutil.Int(codeStr)
			key := getMsgKey(tag, code)
			if err := cacheManager.Set(ctx, key, msg,
				store.WithTags([]string{"lang", tag.String()}),
				store.WithExpiration(langCacheTTL),
			); err != nil {
				//global.Log.Errorf("lang set failed: lang=%s, code=%d, msg=%s", language, k, msg)
				return xerror.Wrapf(err, "lang set failed: lang=%s, code=%d, msg=%s", tag, code, msg)
			}
		}
	}
	for tag := range supportedSet {
		supportedLanguages = append(supportedLanguages, tag)
	}

	return nil
}
