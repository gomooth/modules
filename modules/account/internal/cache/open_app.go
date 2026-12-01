package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gomooth/framework/dbcache"
	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"

	"server-api/internal/global"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IOpenAPPCache interface {
	Paginate(ctx context.Context, opt dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, uint, error)
	First(ctx context.Context, id uint) (*model.OpenAPP, error)
	FirstByAppID(ctx context.Context, appID string) (*model.OpenAPP, error)
	ClearAll(ctx context.Context) error
}

type openAPP struct {
	name string
}

func NewOpenAPP() IOpenAPPCache {
	return &openAPP{
		name: "openApp",
	}
}

func (s *openAPP) getCacher() (dbcache.IDBCache[model.OpenAPP, filter.OpenAPP], error) {
	key := s.name
	cacheManger, err := global.StringCacheManager()
	if err != nil {
		return nil, err
	}

	return dbcache.New[model.OpenAPP, filter.OpenAPP](
		key,
		cacheManger,
		dbcache.WithExpiration(time.Hour), // 默认15分钟，改成1小时缓存
	), nil
}

func (s *openAPP) Paginate(ctx context.Context, opt dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, uint, error) {
	cacher, err := s.getCacher()
	if err != nil {
		return nil, 0, err
	}
	return cacher.Paginate(ctx, opt, func(ctx context.Context) ([]*model.OpenAPP, uint, error) {
		return dao.NewOpenAPP().Paginate(ctx, opt)
	})
}

func (s *openAPP) First(ctx context.Context, id uint) (*model.OpenAPP, error) {
	if id == 0 {
		return nil, xerror.New("id error")
	}
	cacher, err := s.getCacher()
	if err != nil {
		return nil, err
	}
	return cacher.First(ctx, id, func(ctx context.Context) (*model.OpenAPP, error) {
		return dao.NewOpenAPP().First(ctx, id)
	})
}

func (s *openAPP) FirstByAppID(ctx context.Context, appID string) (*model.OpenAPP, error) {
	if len(appID) == 0 {
		return nil, xerror.New("id error")
	}
	cacher, err := s.getCacher()
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("byAppID:%s", appID)
	result, err := cacher.Remember(ctx, key, func(ctx context.Context) ([]byte, error) {
		record, err := dao.NewOpenAPP().FirstByAppID(ctx, appID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(record)
	})
	if err != nil {
		return nil, err
	}
	var record model.OpenAPP
	if err := json.Unmarshal(result, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (s *openAPP) ClearAll(ctx context.Context) error {
	cacher, err := s.getCacher()
	if err != nil {
		return err
	}
	return cacher.Clear(ctx, dbcache.ClearWithAll(true))
}
