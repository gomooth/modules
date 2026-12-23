// 绑定管理：管理侧分页/按用户查/强制解绑 + 个人绑定页/自助解绑。
// 管理侧无防锁死限制（离职回收/排障用），自助侧必须防锁死——两条路径的
// 语义差异集中在本文件对 user.HasPassword / CountByUser 的取舍上。

package oidc

import (
	"context"
	"log/slog"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
	"server-api/shared/ecode"
)

// PaginateProviderBindings 身份源下的绑定分页（管理侧绑定管理抽屉）：默认
// id DESC，Keyword 按本地用户 account/nickname 包含检索，逐行附本地用户
// account/nickname/state（先收集 userIDs 再去重逐一 First——绑定行数量级小，
// 同一用户多绑定时省去重复查询）。
func (s *Service) PaginateProviderBindings(ctx context.Context, in *PaginateBindingsRequest) ([]*ProviderBindingEntity, uint, error) {
	if in.ProviderID == 0 {
		return nil, 0, xerror.NewXCode(ecode.ErrorBadRequest)
	}

	records, total, err := dao.NewOIDCAccountBind().Paginate(ctx, dbquery.NewQuery(
		filter.OIDCBind{ProviderID: in.ProviderID, Keyword: in.Keyword},
		dbquery.WithSorts[filter.OIDCBind](in.Sort),
		dbquery.WithOffsetPage[filter.OIDCBind](in.Start, in.Limit),
	))
	if err != nil {
		return nil, 0, err
	}

	users, err := loadBindUsers(ctx, records)
	if err != nil {
		return nil, 0, err
	}
	provider, err := firstProvider(ctx, in.ProviderID)
	if err != nil {
		return nil, 0, err
	}

	entities := make([]*ProviderBindingEntity, 0, len(records))
	for _, record := range records {
		entities = append(entities, toProviderBindingEntity(record, provider, users[record.UserID]))
	}
	return entities, total, nil
}

// ListUserBindings 指定用户的全部绑定（按用户查绑定接口，供后续用户管理页
// 消费）：绑定先后 id ASC，附身份源名与本地用户信息。
func (s *Service) ListUserBindings(ctx context.Context, userID uint) ([]*ProviderBindingEntity, error) {
	if userID == 0 {
		return nil, xerror.NewXCode(ecode.ErrorBadRequest)
	}

	records, err := dao.NewOIDCAccountBind().ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	users, err := loadBindUsers(ctx, records)
	if err != nil {
		return nil, err
	}
	providers, err := loadBindProviders(ctx, records)
	if err != nil {
		return nil, err
	}

	entities := make([]*ProviderBindingEntity, 0, len(records))
	for _, record := range records {
		entities = append(entities, toProviderBindingEntity(record, providers[record.ProviderID], users[record.UserID]))
	}
	return entities, nil
}

// MyBindings 个人绑定页：全部启用身份源 × 当前用户绑定状态（停用源不出现，
// 让前端只对可用身份源给绑定入口）；hasPassword/canUnbind 供防锁死提示。
// canUnbind 按「启用且未软删身份源上的绑定」判定——停用源登录不可达，其绑定
// 不构成剩余登录方式：该项可解绑 = 有本地密码 或 （启用源绑定数 - 该项自身
// 占用 1）≥ 1。
func (s *Service) MyBindings(ctx context.Context, userID uint) (*MyBindingsResponse, error) {
	user, err := dao.NewVWUser().First(ctx, userID)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	providers, err := dao.NewOIDCProvider().ListEnabled(ctx)
	if err != nil {
		return nil, err
	}
	binds, err := dao.NewOIDCAccountBind().ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	hasPassword := user.HasPassword()
	enabledIDs := make(map[uint]struct{}, len(providers))
	for _, provider := range providers {
		enabledIDs[provider.ID] = struct{}{}
	}
	enabledBindCount := 0
	bindByProvider := make(map[uint]*model.OIDCAccountBind, len(binds))
	for _, bind := range binds {
		bindByProvider[bind.ProviderID] = bind
		if _, ok := enabledIDs[bind.ProviderID]; ok {
			enabledBindCount++
		}
	}

	items := make([]*MyProviderBindingEntity, 0, len(providers))
	for _, provider := range providers {
		remaining := enabledBindCount
		if _, bound := bindByProvider[provider.ID]; bound {
			remaining-- // 该项自身占用 1：解掉它之后再数
		}
		items = append(items, toMyBindingEntity(provider, bindByProvider[provider.ID],
			hasPassword, hasPassword || remaining >= 1))
	}
	return &MyBindingsResponse{HasPassword: hasPassword, Items: items}, nil
}

// UnbindMine 自助解绑：严格限定本人记录（归属不符按不存在折叠，不泄露
// 存在性）；无本地密码且解掉后不再剩任何「启用源绑定」时拒绝（11029 防锁死
// ——停用/软删身份源的绑定登录不可达，不构成剩余登录方式；按排除当前待解绑
// 行后的剩余计数判断，唯一启用源绑定不被误放行）。
func (s *Service) UnbindMine(ctx context.Context, userID uint, bindID uint) error {
	binds := dao.NewOIDCAccountBind()
	bind, err := firstBind(ctx, bindID)
	if err != nil {
		return err
	}
	if bind.UserID != userID {
		// 归属不符与不存在同形：调用方无法探测他人绑定 ID 是否有效
		return xerror.NewXCode(moecode.OIDCProviderNotFound, "绑定记录不存在")
	}

	user, err := dao.NewVWUser().First(ctx, userID)
	if err != nil {
		return xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}
	if !user.HasPassword() {
		remaining, err := remainingEnabledBindCount(ctx, binds, userID, bindID)
		if err != nil {
			return err
		}
		if remaining < 1 {
			return xerror.NewXCode(moecode.OIDCUnbindLastAuth)
		}
	}

	if _, err := binds.Delete(ctx, bindID); err != nil {
		return xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}
	emitAudit(ctx, objTypeBind, bind.ID, actionBindUnbind, toBindingEntity(bind), nil)
	return nil
}

// AdminUnbind 管理员强制解绑：不受防锁死限制（离职回收/排障用，界面给强
// 确认提示），产出审计事件。
func (s *Service) AdminUnbind(ctx context.Context, bindID uint) error {
	bind, err := firstBind(ctx, bindID)
	if err != nil {
		return err
	}

	if _, err := dao.NewOIDCAccountBind().Delete(ctx, bindID); err != nil {
		return xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}
	emitAudit(ctx, objTypeBind, bind.ID, actionBindAdminUnbind, toBindingEntity(bind), nil)
	return nil
}

// ---- 绑定侧辅助 ----

// firstBind 取绑定行：不存在折叠为 11021 同形（404「绑定记录不存在」）——
// 绑定错误码未单列，复用同号的 404 形态并给出准确文案。
func firstBind(ctx context.Context, bindID uint) (*model.OIDCAccountBind, error) {
	bind, err := dao.NewOIDCAccountBind().First(ctx, bindID)
	if err != nil {
		if xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return nil, xerror.NewXCode(moecode.OIDCProviderNotFound, "绑定记录不存在")
		}
		return nil, err
	}
	return bind, nil
}

// remainingEnabledBindCount 用户名下「启用且未软删身份源」的绑定数（排除
// excludeBindID——防锁死的剩余登录方式按解掉当前行之后的可达绑定判断）。
// 两段查询内存计数，禁循环内 DAO。
func remainingEnabledBindCount(ctx context.Context, binds dao.IOIDCAccountBind, userID, excludeBindID uint) (int, error) {
	records, err := binds.ListByUser(ctx, userID)
	if err != nil {
		return 0, err
	}
	enabled, err := dao.NewOIDCProvider().ListEnabled(ctx)
	if err != nil {
		return 0, err
	}
	enabledIDs := make(map[uint]struct{}, len(enabled))
	for _, provider := range enabled {
		enabledIDs[provider.ID] = struct{}{}
	}

	remaining := 0
	for _, record := range records {
		if record.ID == excludeBindID {
			continue
		}
		if _, ok := enabledIDs[record.ProviderID]; ok {
			remaining++
		}
	}
	return remaining, nil
}

// loadBindUsers 绑定行集合 → 本地用户映射（循环外按 userID 去重批量取——
// 禁循环内 DAO；BriefUsers 回 User 全列含 state/nickname；
// 用户已被删时按空缺展示，不挡列表）。
func loadBindUsers(ctx context.Context, records []*model.OIDCAccountBind) (map[uint]*model.VWUser, error) {
	ids := distinctBindRefs(records, func(r *model.OIDCAccountBind) uint { return r.UserID })
	users := make(map[uint]*model.VWUser, len(ids))
	if len(ids) == 0 {
		return users, nil
	}

	rows, err := dao.BriefUsers(ctx, ids)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	for _, row := range rows {
		users[row.ID] = &model.VWUser{User: row}
	}
	if len(users) < len(ids) {
		// 绑定残留而部分用户不存在：行照出，用户字段留空
		slog.WarnContext(ctx, "oidc: 绑定引用的部分用户不存在",
			"requested", len(ids), "found", len(users))
	}
	return users, nil
}

// loadBindProviders 绑定行集合 → 身份源映射（循环外按 providerID 去重批量取，
// 形态同 loadBindUsers；身份源被删时按空缺展示）。
func loadBindProviders(ctx context.Context, records []*model.OIDCAccountBind) (map[uint]*model.OIDCProvider, error) {
	ids := distinctBindRefs(records, func(r *model.OIDCAccountBind) uint { return r.ProviderID })
	providers := make(map[uint]*model.OIDCProvider, len(ids))
	if len(ids) == 0 {
		return providers, nil
	}

	rows, err := dao.NewOIDCProvider().List(ctx, dbquery.NewQuery(filter.OIDCProvider{IDs: ids}))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		providers[row.ID] = row
	}
	if len(providers) < len(ids) {
		// 身份源被删而绑定残留：行照出，来源字段留空
		slog.WarnContext(ctx, "oidc: 绑定引用的部分身份源不存在",
			"requested", len(ids), "found", len(providers))
	}
	return providers, nil
}

// distinctBindRefs 绑定行集合去重收集非零引用 ID（收集在循环外，查询禁入循环）。
func distinctBindRefs(records []*model.OIDCAccountBind, pick func(*model.OIDCAccountBind) uint) []uint {
	seen := make(map[uint]struct{}, len(records))
	ids := make([]uint, 0, len(records))
	for _, record := range records {
		id := pick(record)
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// ---- 模型转换 ----

// toBindingEntity 绑定行 → 绑定实体（外部身份快照，无本地用户信息）。
func toBindingEntity(record *model.OIDCAccountBind) *BindingEntity {
	return &BindingEntity{
		ID:            record.ID,
		ProviderID:    record.ProviderID,
		UserID:        record.UserID,
		Subject:       record.Subject,
		Username:      record.Username,
		Email:         record.Email,
		Nickname:      record.Nickname,
		BindTime:      record.BindAt.Format(timeLayout),
		LastLoginTime: formatTime(record.LastLoginAt),
	}
}

// toProviderBindingEntity 管理侧绑定实体：附身份源与本地用户展示字段
// （provider/user 缺失时按空缺展示——软引用行可先于引用对象消失）。
func toProviderBindingEntity(record *model.OIDCAccountBind, provider *model.OIDCProvider, user *model.VWUser) *ProviderBindingEntity {
	entity := &ProviderBindingEntity{
		BindingEntity: *toBindingEntity(record),
	}
	if provider != nil {
		entity.ProviderName = provider.Name
		entity.ProviderDisplayName = provider.DisplayName
	}
	if user != nil {
		entity.UserAccount = user.Account
		entity.UserNickname = user.Nickname
		entity.UserState = user.State
		entity.UserStateText = user.StateText()
	}
	return entity
}

// toMyBindingEntity 个人绑定页条目：绑定行缺失=未绑定（binding 为空）。
func toMyBindingEntity(provider *model.OIDCProvider, bind *model.OIDCAccountBind, hasPassword, canUnbind bool) *MyProviderBindingEntity {
	entity := &MyProviderBindingEntity{
		ProviderID:  provider.ID,
		Name:        provider.Name,
		DisplayName: provider.DisplayName,
		Bound:       bind != nil,
		HasPassword: hasPassword,
		CanUnbind:   canUnbind,
	}
	if bind != nil {
		entity.Binding = toBindingEntity(bind)
	}
	return entity
}
