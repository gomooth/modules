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

func Init(ctx context.Context) error {
	if !global.Config().Data.Cache.Enabled {
		slog.WarnContext(ctx, "lang init skip, because cache is disabled")
		return nil
	}

	cacheManager, err := global.StringCacheManager()
	if nil != err {
		return xerror.Wrap(err, "get cache manager failed")
	}
	// 清空旧缓存
	_ = cacheManager.Invalidate(ctx, store.WithInvalidateTags([]string{"lang"}))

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

	return nil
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
