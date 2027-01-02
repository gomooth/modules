package dao

import (
	"context"
	"errors"
	"time"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/model"
)

type user struct {
	db *gorm.DB
}

type IUser interface {
	Create(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat) error
	Update(ctx context.Context, id uint, changes UserChanges, genres []int8) error
	CreateAndBindThirdUser(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat, thirdUserID uint) error
	UpdateLoginAudit(ctx context.Context, id uint, at time.Time, ip string) error
	UpdatePassword(ctx context.Context, id uint, password string) error
	SoftDelete(ctx context.Context, id uint) error
	AccountExistsUnscoped(ctx context.Context, account string) (bool, error)
	// UpdateEmailIfBlank 空邮箱定向补填（OIDC 绑定登录的资料回填路径）：
	// 条件列更新（WHERE email=''）原子判空——读后写并发窗口里对手先补的
	// 邮箱不会被覆盖（RowsAffected=0 即已有邮箱，调用方静默跳过）。
	UpdateEmailIfBlank(ctx context.Context, userID uint, email string) (bool, error)
	// SoftDeleteCascadeOIDC 软删用户并同事务级联软删其 OIDC 绑定行：
	// users.account 唯一索引含软删行（账号名永久不可复用），绑定随用户
	// 一起退场——同一外部身份后续重登可走自动建号而不被失效绑定阻断。
	SoftDeleteCascadeOIDC(ctx context.Context, userID uint) error
}

// UserChanges 修改用户的按列变更集；Password 为空表示不改密；Email 为指针
// 三态：nil=不写列（不改）、指针空串=清空、指针非空=覆盖。
type UserChanges struct {
	Account, Nickname, AvatarURL string
	Email                        *string
	State                        int8
	CheckedGenre                 uint8
	Password                     string
}

// NewUser 构造用户 DAO（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewUser() IUser {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &user{}
	}
	return &user{db: db}
}

// insertIgnore 按 dialector 返回「重复行静默忽略」插入子句
// （mysql=INSERT IGNORE / sqlite=INSERT OR IGNORE / postgres=ON CONFLICT DO NOTHING）。
func insertIgnore(db *gorm.DB) []clause.Expression {
	switch db.Name() {
	case "sqlite":
		return []clause.Expression{clause.Insert{Modifier: "OR IGNORE"}}
	case "postgres":
		return []clause.Expression{clause.OnConflict{DoNothing: true}}
	default: // mysql
		return []clause.Expression{clause.Insert{Modifier: "IGNORE"}}
	}
}

func (u *user) Create(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if record.ID > 0 || len(genres) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 创建用户
		if err := tx.Create(record).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写统计
		stat.UserID = record.ID
		if err := tx.Create(stat).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写角色
		roles := make([]*model.UserRole, 0)
		for _, genre := range genres {
			roles = append(roles, &model.UserRole{
				Genre:  uint8(genre),
				UserID: record.ID,
			})
		}
		if err := tx.Clauses(insertIgnore(tx)...).CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		return nil
	})
}

func (u *user) Update(ctx context.Context, id uint, changes UserChanges, genres []int8) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}
	// 空角色列表拒绝：角色按差集同步，空切片直通即静默清空该用户全部
	// 角色——与 Create 同口径（syncUserRoles 内同口径兜底）
	if len(genres) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 按列更新只写资料列：登录审计列、创建时间等不在变更集内的列原样保留。
		// updated_at 不手写——gorm 对 map 更新自动维护该列。
		columns := map[string]any{
			"account":       changes.Account,
			"nickname":      changes.Nickname,
			"avatar_url":    changes.AvatarURL,
			"state":         changes.State,
			"checked_genre": changes.CheckedGenre,
		}
		if changes.Email != nil {
			columns["email"] = *changes.Email
		}
		if len(changes.Password) > 0 {
			columns["password"] = changes.Password
		}
		if err := tx.Model(&model.User{}).Where("id = ?", id).Updates(columns).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		return syncUserRoles(tx, id, genres)
	})
}

// syncUserRoles 按目标角色集差集同步用户的角色行：未软删且角色在目标集内的
// 既有绑定保留（主键不变）；软删的与目标集之外的行按主键硬删；目标集里
// 缺少的插入。genres 去重后为空即拒绝（直通即清空该用户全部角色）。
func syncUserRoles(tx *gorm.DB, userID uint, genres []int8) error {
	wanted := make(map[uint8]struct{}, len(genres))
	for _, genre := range genres {
		wanted[uint8(genre)] = struct{}{}
	}
	if len(wanted) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	var rows []model.UserRole
	if err := tx.Unscoped().Where("user_id = ?", userID).Find(&rows).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}

	// 先删后插：软删行与待插行共用 (genre, user_id) 唯一键，顺序反了会撞唯一索引
	staleIDs := make([]uint, 0, len(rows))
	for _, row := range rows {
		if _, ok := wanted[row.Genre]; ok && !row.DeletedAt.Valid {
			delete(wanted, row.Genre) // 既有有效绑定：保留，主键不变
			continue
		}
		staleIDs = append(staleIDs, row.ID)
	}
	if len(staleIDs) > 0 {
		if err := tx.Unscoped().Where("id IN ?", staleIDs).Delete(&model.UserRole{}).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
	}

	if len(wanted) > 0 {
		roles := make([]*model.UserRole, 0, len(wanted))
		for genre := range wanted {
			roles = append(roles, &model.UserRole{
				Genre:  genre,
				UserID: userID,
			})
		}
		if err := tx.CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
	}

	return nil
}

func (u *user) CreateAndBindThirdUser(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat, thirdUserID uint) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if record.ID > 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 查找已有记录（含软删除）：若 account 曾被软删除则恢复，否则新建
		var existing model.User
		err := tx.Unscoped().Where("account = ?", record.Account).First(&existing).Error
		if err == nil {
			record.ID = existing.ID
			record.CreatedAt = existing.CreatedAt
			if err := tx.Unscoped().Model(&model.User{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"nickname":   record.Nickname,
					"password":   record.Password,
					"deleted_at": nil, // 清空删除状态
				}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(record).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		} else {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写统计
		stat.UserID = record.ID
		if err := tx.Where("user_id = ?", record.ID).FirstOrCreate(stat).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写角色
		roles := make([]*model.UserRole, 0)
		for _, genre := range genres {
			roles = append(roles, &model.UserRole{
				Genre:  uint8(genre),
				UserID: record.ID,
			})
		}
		if err := tx.Clauses(insertIgnore(tx)...).
			CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 绑定第三方用户
		switch stat.FromPlatformID {
		case attr.UserFromPlatformAccount:
			// skip
		case attr.UserFromPlatformWechat:
			if err := tx.Model(model.UserWechat{}).
				Where("id = ?", thirdUserID).
				Updates(map[string]any{
					"user_id": record.ID,
					"bind_at": time.Now(),
				}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		case attr.UserFromPlatformAlipay:
			if err := tx.Model(model.UserAlipay{}).
				Where("id = ?", thirdUserID).
				Updates(map[string]any{
					"user_id": record.ID,
					"bind_at": time.Now(),
				}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		default:
			return xerror.New("not support user from platform")
		}

		return nil
	})
}

// UpdateLoginAudit 只写审计列（最后登录时间与 IP）——登录入口读出的整行快照
// 不回写，窗口内的封禁/改密不会被旧值覆盖。
func (u *user) UpdateLoginAudit(ctx context.Context, id uint, at time.Time, ip string) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}

	if err := u.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"last_login_at": at,
			"last_login_ip": ip,
		}).Error; nil != err {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}

// UpdatePassword 只写密码列——改密入口读出的整行快照不回写。
func (u *user) UpdatePassword(ctx context.Context, id uint, password string) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}
	if len(password) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	if err := u.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"password": password,
		}).Error; nil != err {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}

// SoftDelete 单表软删用户（置 deleted_at）：角色行与统计行原样保留。账号占用
// 不随软删释放（users.account 唯一索引跨软删行生效，见 AccountExistsUnscoped），
// 同账号重建须走复活路径而非新建。
func (u *user) SoftDelete(ctx context.Context, id uint) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}

	if err := u.db.WithContext(ctx).Delete(&model.User{}, id).Error; nil != err {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}

// UpdateEmailIfBlank 空邮箱定向补填（OIDC 绑定登录的资料回填）：
// 条件定向列更新（gorm .Update 单列写入——非全行 Save，消除读改写窗口的毫秒级
// 丢更新；updated_at 随写照常顺延），且 WHERE 限定 email 为空串，保证只补空——
// 并发里先落的其他来源邮箱原样保留。返回是否实际写入。
func (u *user) UpdateEmailIfBlank(ctx context.Context, userID uint, email string) (bool, error) {
	if u.db == nil {
		return false, xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if userID == 0 || email == "" {
		return false, xerror.NewXCode(xcode.DBRequestParamError)
	}
	res := u.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ? AND email = ?", userID, "").
		Update("email", email)
	if res.Error != nil {
		return false, xerror.WrapWithXCode(res.Error, xcode.DBFailed)
	}
	return res.RowsAffected > 0, nil
}

// SoftDeleteCascadeOIDC 软删用户 + 同事务级联软删其 OIDC 绑定行：
// 两表同事务保证不留「用户已删、绑定残留」的中间态（残留绑定会阻断同外部身份
// 的自动建号）。
func (u *user) SoftDeleteCascadeOIDC(ctx context.Context, userID uint) error {
	if u.db == nil {
		return xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	if userID == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&model.User{}, userID).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		if err := tx.Where("user_id = ?", userID).Delete(&model.OIDCAccountBind{}).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		return nil
	})
}

// AccountExistsUnscoped 账号是否已被占用（含软删行）：users.account 唯一索引
// 不因软删释放，建号前的占用判定必须跨软删行——只看默认 scope 会把软删账号
// 判成可用，重建即撞唯一键。
func (u *user) AccountExistsUnscoped(ctx context.Context, account string) (bool, error) {
	if u.db == nil {
		return false, xerror.New("account dao.user: database connection " + DBName() + " unavailable")
	}
	var n int64
	if err := u.db.WithContext(ctx).Unscoped().Model(&model.User{}).
		Where("account = ?", account).
		Count(&n).Error; nil != err {
		return false, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return n > 0, nil
}
