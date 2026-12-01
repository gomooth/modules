package cache

import (
	"context"
	"time"

	"github.com/gomooth/framework/dbcache"
	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"

	"server-api/internal/global"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IUserCache interface {
	Paginate(ctx context.Context, opt dbquery.IQuery[filter.User]) ([]*model.VWUser, uint, error)
	First(ctx context.Context, id uint) (*model.VWUser, error)
	Clear(ctx context.Context) error
}

type user struct {
	name string
}

func NewUser() IUserCache {
	return &user{
		name: "user",
	}
}

func (s *user) getCacher() (dbcache.IDBCache[model.VWUser, filter.User], error) {
	key := s.name
	cacheManger, err := global.StringCacheManager()
	if err != nil {
		return nil, err
	}

	return dbcache.New[model.VWUser, filter.User](
		key,
		cacheManger,
		dbcache.WithExpiration(time.Hour), // 默认15分钟，改成1小时缓存
	), nil
}

func (s *user) Paginate(ctx context.Context, opt dbquery.IQuery[filter.User]) ([]*model.VWUser, uint, error) {
	cacher, err := s.getCacher()
	if err != nil {
		return nil, 0, err
	}
	return cacher.Paginate(ctx, opt, func(ctx context.Context) ([]*model.VWUser, uint, error) {
		return dao.NewVWUser().Paginate(ctx, opt)
	})
}

func (s *user) First(ctx context.Context, id uint) (*model.VWUser, error) {
	if id == 0 {
		return nil, xerror.New("id error")
	}
	cacher, err := s.getCacher()
	if err != nil {
		return nil, err
	}
	return cacher.First(ctx, id, func(ctx context.Context) (*model.VWUser, error) {
		return dao.NewVWUser().First(ctx, id)
	})
}

func (s *user) Clear(ctx context.Context) error {
	cacher, err := s.getCacher()
	if err != nil {
		return err
	}
	return cacher.Clear(ctx, dbcache.ClearWithAll(true))
}
