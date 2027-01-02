package oidc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gomooth/framework/dberror"
	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/registry"
	"server-api/internal/secrets"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
	oidc "server-api/modules/account/internal/oidc"
	sharedaudit "server-api/shared/audit"
	"server-api/shared/ecode"
)

// beforeUpdateProviderSaveHook 身份源 Save 落库前的测试注入缝（生产恒 nil，
// 严禁非测试代码赋值）：改名查重与 Save 之间的并发抢注窗口用例在此制造对手
// 写入，使 Save 撞真实 uk_oidc_providers_name 唯一索引——与
// beforeCreateUserBindHook 同族的测试缝。
var beforeUpdateProviderSaveHook func(ctx context.Context)

// Service OIDC 身份源与绑定管理（无状态，controller 直接实例化）。
type Service struct{}

// 审计对象类型：身份源配置与账号绑定分开建档（(object_type, object_id) 检索口径）。
const (
	objTypeProvider = "oidc_provider"
	objTypeBind     = "oidc_bind"
)

// 审计动作名（领域审计事件经 events.TopicAuditDomain 由 audit 模块落库）。
const (
	actionProviderCreate  = "oidc_provider.create"
	actionProviderUpdate  = "oidc_provider.update"
	actionProviderDelete  = "oidc_provider.delete"
	actionProviderTest    = "oidc_provider.test"
	actionBindUnbind      = "oidc_bind.unbind"
	actionBindAdminUnbind = "oidc_bind.admin_unbind"
)

// 测试连接状态取值（oidc_providers.status 列的值域）。
const (
	providerStatusOK    = "ok"
	providerStatusError = "error"
)

// 默认值（与表列默认一致：入参留空时回填，保证行数据可预期）。
const (
	defaultScopes       = "openid profile email"
	defaultAccountClaim = "preferred_username"
)

// 协议客户端单例：Provider 缓存属 Client 实例私有，多身份源共享同一实例才能
// 命中缓存（身份源少，缓存上限内不淘汰）。
var (
	sharedClient     oidc.Client
	sharedClientOnce sync.Once
)

// ClientFactory 协议客户端工厂：默认惰性单例（Provider 缓存在 Client 内部，
// 配置变更经 CacheKey 自然失效）；测试直接赋值换 *oidc.FakeClient（用例尾部
// 还原默认工厂）。
var ClientFactory = defaultClientFactory

func defaultClientFactory() oidc.Client {
	sharedClientOnce.Do(func() { sharedClient = oidc.NewClient() })
	return sharedClient
}

// SECTION: 身份源查询

// ListPublicProviders 登录页公开身份源摘要：仅启用项，展示序 sort_order ASC,
// id ASC（dao.ListEnabled 同序）；永不返回配置细节。
func (s *Service) ListPublicProviders(ctx context.Context) ([]*PublicProviderEntity, error) {
	records, err := dao.NewOIDCProvider().ListEnabled(ctx)
	if err != nil {
		return nil, err
	}

	entities := make([]*PublicProviderEntity, 0, len(records))
	for _, record := range records {
		entities = append(entities, toPublicProviderEntity(record))
	}
	return entities, nil
}

// ListProviders 身份源管理列表：全量倒序（列表默认 id DESC 铁律），附绑定数
// 与脱敏后的测试连接状态。
func (s *Service) ListProviders(ctx context.Context) ([]*ProviderEntity, error) {
	records, err := dao.NewOIDCProvider().List(ctx, dbquery.NewQuery(filter.OIDCProvider{}))
	if err != nil {
		return nil, err
	}

	ids := make([]uint, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.ID)
	}
	counts, err := dao.NewOIDCProvider().BindCounts(ctx, ids)
	if err != nil {
		return nil, err
	}

	entities := make([]*ProviderEntity, 0, len(records))
	for _, record := range records {
		entities = append(entities, toProviderEntity(record, counts[record.ID]))
	}
	return entities, nil
}

// GetProvider 身份源详情（脱敏）。
func (s *Service) GetProvider(ctx context.Context, id uint) (*ProviderEntity, error) {
	record, err := firstProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	return toProviderEntity(record, mustBindCount(ctx, id)), nil
}

// SECTION: 身份源写操作

// CreateProvider 创建身份源：重名查重、密钥加密落库、自动建号的默认角色经
// 角色钩子校验，产出脱敏审计事件。
func (s *Service) CreateProvider(ctx context.Context, in *CreateProviderRequest) (*ProviderEntity, error) {
	providers := dao.NewOIDCProvider()

	// 重名查重：命中（err==nil）才折叠「已存在」；其余 DB 错误原样上抛
	//（连接故障误报「已存在」误导排障）。软删行不拦——同名可重建由 DAO
	// 建入前先清软删撞键行保证
	if _, err := providers.FirstByName(ctx, in.Name); err == nil {
		return nil, xerror.NewXCode(moecode.OIDCProviderNameExists)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, err
	}

	cipher, err := encryptSecret(in.ClientSecret)
	if err != nil {
		return nil, err
	}
	// 自动建号必须有可用默认角色：开着的自动建号配上失效角色，首登会建出
	// 无法登录的账号——创建期就挡下（校验经角色模块注入位裁决）
	if in.AutoCreateUser {
		if err := checkDefaultRole(ctx, in.DefaultRoleID); err != nil {
			return nil, err
		}
	}

	record := &model.OIDCProvider{
		Name:               in.Name,
		DisplayName:        in.DisplayName,
		IssuerURL:          strings.TrimSpace(in.IssuerURL),
		InternalURL:        strings.TrimSpace(in.InternalURL),
		ClientID:           in.ClientID,
		ClientSecret:       cipher,
		Scopes:             cmpDefault(in.Scopes, defaultScopes),
		RedirectURI:        strings.TrimSpace(in.RedirectURI),
		Enabled:            in.Enabled,
		AutoCreateUser:     boolPtr(in.AutoCreateUser),
		DefaultRoleID:      in.DefaultRoleID,
		AutoBindByAccount:  in.AutoBindByAccount,
		AccountClaim:       cmpDefault(in.AccountClaim, defaultAccountClaim),
		InsecureSkipVerify: in.InsecureSkipVerify,
		SortOrder:          in.SortOrder,
	}
	if err := providers.Create(ctx, record); err != nil {
		// 查重与写入之间有并发窗口，唯一索引兜底转业务码
		if dberror.IsDuplicateEntry(err) {
			return nil, xerror.NewXCode(moecode.OIDCProviderNameExists)
		}
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	entity := toProviderEntity(record, 0)
	emitAudit(ctx, objTypeProvider, record.ID, actionProviderCreate, nil, entity)
	return entity, nil
}

// UpdateProvider 修改身份源：整体替换；clientSecret 留空保留原密文（先读旧行
// 再覆盖），改名查重排除自身，自动建号的默认角色同创建期校验。
func (s *Service) UpdateProvider(ctx context.Context, id uint, in *ModifyProviderRequest) (*ProviderEntity, error) {
	providers := dao.NewOIDCProvider()
	record, err := firstProvider(ctx, id)
	if err != nil {
		return nil, err
	}

	// 改名查重（改回自己的名字不算撞名）
	if record.Name != in.Name {
		if exist, err := providers.FirstByName(ctx, in.Name); err == nil && exist.ID != id {
			return nil, xerror.NewXCode(moecode.OIDCProviderNameExists)
		} else if err != nil && !xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return nil, err
		}
	}

	cipher, err := mergeSecret(record.ClientSecret, in.ClientSecret)
	if err != nil {
		return nil, err
	}
	if in.AutoCreateUser {
		if err := checkDefaultRole(ctx, in.DefaultRoleID); err != nil {
			return nil, err
		}
	}

	before := toProviderEntity(record, mustBindCount(ctx, id))
	record.Name = in.Name
	record.DisplayName = in.DisplayName
	record.IssuerURL = strings.TrimSpace(in.IssuerURL)
	record.InternalURL = strings.TrimSpace(in.InternalURL)
	record.ClientID = in.ClientID
	record.ClientSecret = cipher
	record.Scopes = cmpDefault(in.Scopes, defaultScopes)
	record.RedirectURI = strings.TrimSpace(in.RedirectURI)
	record.Enabled = in.Enabled
	record.AutoCreateUser = boolPtr(in.AutoCreateUser)
	record.DefaultRoleID = in.DefaultRoleID
	record.AutoBindByAccount = in.AutoBindByAccount
	record.AccountClaim = cmpDefault(in.AccountClaim, defaultAccountClaim)
	record.InsecureSkipVerify = in.InsecureSkipVerify
	record.SortOrder = in.SortOrder

	// 测试缝（生产恒 nil）：并发抢注窗口用例在查重与落库之间制造对手写入
	if beforeUpdateProviderSaveHook != nil {
		beforeUpdateProviderSaveHook(ctx)
	}

	if err := providers.Save(ctx, record); err != nil {
		// 查重与写入之间有并发窗口（对手抢注目标名），唯一索引兜底转业务码
		if dberror.IsDuplicateEntry(err) {
			return nil, xerror.NewXCode(moecode.OIDCProviderNameExists)
		}
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	// UpdatedAt 已随保存推进：协议层 Provider 缓存键（id:updatedAt）自然失效
	entity := toProviderEntity(record, before.BindCount)
	emitAudit(ctx, objTypeProvider, record.ID, actionProviderUpdate, before, entity)
	return entity, nil
}

// DeleteProvider 软删身份源：仍存在未解绑绑定时拒绝（孤儿绑定静默残留不可查），
// 删后同名可重建（DAO 建入前先清同名软删撞键行）。
func (s *Service) DeleteProvider(ctx context.Context, id uint) error {
	providers := dao.NewOIDCProvider()
	record, err := firstProvider(ctx, id)
	if err != nil {
		return err
	}
	// 删除前置校验 fail-closed：计数失败上抛（不能因统计故障放行删除）；
	// 容错形态的 mustBindCount 只用于展示列
	counts, err := dao.NewOIDCProvider().BindCounts(ctx, []uint{id})
	if err != nil {
		return err
	}
	if counts[id] > 0 {
		return xerror.NewXCode(moecode.OIDCProviderHasBindings)
	}

	if _, err := providers.Delete(ctx, id); err != nil {
		return xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}
	emitAudit(ctx, objTypeProvider, id, actionProviderDelete, toProviderEntity(record, 0), nil)
	return nil
}

// TestProvider 测试连接：按配置（internal_url 优先改写传输、issuer_url 原样）
// 拉取 Discovery；结果写回状态三字段并返回端点摘要——失败落库原因后返回明确
// 错误（前端可展示原因，列表页也能从行上看到最近一次结果）。
func (s *Service) TestProvider(ctx context.Context, id uint) (*TestProviderResult, error) {
	providers := dao.NewOIDCProvider()
	record, err := firstProvider(ctx, id)
	if err != nil {
		return nil, err
	}

	info, err := ClientFactory().Discover(ctx, protocolConfig(record, ""))
	checkedAt := time.Now()
	result := &TestProviderResult{ProviderID: record.ID, CheckedTime: checkedAt.Format(timeLayout)}

	if err == nil {
		result.Status = providerStatusOK
		result.Issuer = info.Issuer
		result.AuthorizationEndpoint = info.AuthorizationEndpoint
		result.TokenEndpoint = info.TokenEndpoint
		result.JwksURI = info.JWKSURI
		result.UserInfoEndpoint = info.UserInfoEndpoint
		result.Algorithms = info.Algorithms
		record.Status, record.Message, record.CheckedAt = providerStatusOK, "", &checkedAt
	} else {
		// 失败原因落库：列表页从行上即可看到最近一次探测为什么挂
		msg := err.Error()
		result.Status = providerStatusError
		result.Message = msg
		record.Status, record.Message, record.CheckedAt = providerStatusError, msg, &checkedAt
	}

	if saveErr := providers.Save(ctx, record); saveErr != nil {
		return nil, xerror.WrapWithXCode(saveErr, ecode.ErrorSavedData)
	}
	emitAudit(ctx, objTypeProvider, record.ID, actionProviderTest, nil, result)

	if err != nil {
		// 明确错误携带探测失败原因（11033 同码不同文案），前端可就地展示
		return nil, xerror.NewXCodef(moecode.OIDCExchangeFailed, "测试连接失败：%s", result.Message)
	}
	return result, nil
}

// SECTION: 共用辅助

// firstProvider 取身份源行：不存在折叠为 11021（404），其余 DB 错误原样上抛。
func firstProvider(ctx context.Context, id uint) (*model.OIDCProvider, error) {
	record, err := dao.NewOIDCProvider().First(ctx, id)
	if err != nil {
		if xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return nil, xerror.NewXCode(moecode.OIDCProviderNotFound)
		}
		return nil, err
	}
	return record, nil
}

// mustBindCount 统计身份源未解绑绑定数（列表/详情附「已绑定人数」列）。
func mustBindCount(ctx context.Context, id uint) int64 {
	count, err := dao.NewOIDCProvider().BindCounts(ctx, []uint{id})
	if err != nil {
		// 绑定数是展示性字段：统计失败不挡主流程，记日志按 0 展示
		slog.WarnContext(ctx, "oidc: 统计身份源绑定数失败", "provider_id", id, "err", err)
		return 0
	}
	return count[id]
}

// encryptSecret 加密 Client Secret 明文：未配置加密密钥时拒绝保存（11023），
// 绝不明文落库；空串=未配置密钥/Public Client，直接透传。
func encryptSecret(plaintext string) (string, error) {
	if len(plaintext) == 0 {
		return "", nil
	}
	if !secrets.Configured() {
		return "", xerror.NewXCode(moecode.OIDCSecretKeyNotConfigured)
	}
	cipher, err := secrets.Encrypt(plaintext)
	if err != nil {
		if errors.Is(err, secrets.ErrNotConfigured) {
			return "", xerror.NewXCode(moecode.OIDCSecretKeyNotConfigured)
		}
		return "", xerror.Wrap(err, "加密身份源凭证失败")
	}
	return cipher, nil
}

// mergeSecret 修改语义的密钥合并：新值留空=保留原密文（响应不回显密钥，
// 前端「不修改请留空」），传非空明文才重加密覆盖。
func mergeSecret(currentCipher, newPlaintext string) (string, error) {
	if len(newPlaintext) == 0 {
		return currentCipher, nil
	}
	return encryptSecret(newPlaintext)
}

// checkDefaultRole 自动建号默认角色校验：经 registry 注入位反转给角色模块
// 裁决——未注入（出厂无角色模块）或裁决不过（不存在/禁用/super）一律 11034；
// 查询失败按 fail-secure 拒绝（宁可让管理员重选角色，不可放行坏配置）。
func checkDefaultRole(ctx context.Context, roleID uint) error {
	hook, injected := registry.AdminRoleHookFunc()
	if !injected {
		return xerror.NewXCode(moecode.OIDCDefaultRoleInvalid)
	}
	ok, err := hook.CheckDefaultRole(ctx, roleID)
	if err != nil {
		slog.WarnContext(ctx, "oidc: 默认角色校验失败，按拒绝处理", "role_id", roleID, "err", err)
		return xerror.NewXCode(moecode.OIDCDefaultRoleInvalid)
	}
	if !ok {
		return xerror.NewXCode(moecode.OIDCDefaultRoleInvalid)
	}
	return nil
}

// protocolConfig 身份源行 → 协议层配置快照：缓存键随 UpdatedAt（配置变更即
// 失效）、issuer 原样、internal_url 带出（协议层仅在 scheme+host 与 issuer
// 一致时改写传输）。clientSecret 传明文（换票用；Discover 不需要）。
func protocolConfig(record *model.OIDCProvider, clientSecret string) oidc.ProviderConfig {
	return oidc.ProviderConfig{
		CacheKey:           fmt.Sprintf("%d:%d", record.ID, record.UpdatedAt.UnixNano()),
		IssuerURL:          record.IssuerURL,
		InternalURL:        record.InternalURL,
		ClientID:           record.ClientID,
		ClientSecret:       clientSecret,
		Scopes:             strings.Fields(record.Scopes),
		InsecureSkipVerify: record.InsecureSkipVerify,
	}
}

// emitAudit 发领域审计事件：before/after 为脱敏响应实体（密钥只在
// hasClientSecret 布尔里）；审计关闭时事件被丢弃，发送失败只记日志不影响
// 已完成的写操作（契约见 shared/audit.EmitChange）。
func emitAudit(ctx context.Context, objectType string, id uint, action string, before, after any) {
	if err := sharedaudit.EmitChange(ctx, objectType, strconv.FormatUint(uint64(id), 10), action, before, after); err != nil {
		slog.WarnContext(ctx, "account oidc audit emit failed",
			"object_type", objectType, "object_id", id, "action", action, "err", err)
	}
}

// cmpDefault 入参留空回填默认值（表列默认只在 DDL 层生效，显式写行时需同款兜底）。
func cmpDefault(value, fallback string) string {
	if len(strings.TrimSpace(value)) == 0 {
		return fallback
	}
	return strings.TrimSpace(value)
}

// formatTime 可选时间 → 响应文案（空值为空串）。
func formatTime(at *time.Time) string {
	if at == nil {
		return ""
	}
	return at.Format(timeLayout)
}

// SECTION: 模型转换（显式映射：字段来源可见、编译期类型检查）

// toPublicProviderEntity 公开摘要：仅登录页需要的最小字段。
func toPublicProviderEntity(record *model.OIDCProvider) *PublicProviderEntity {
	return &PublicProviderEntity{
		ID:          record.ID,
		Name:        record.Name,
		DisplayName: record.DisplayName,
	}
}

// toProviderEntity 管理实体（脱敏）：密钥只出 hasClientSecret 布尔。
func toProviderEntity(record *model.OIDCProvider, bindCount int64) *ProviderEntity {
	return &ProviderEntity{
		ID:          record.ID,
		CreatedTime: record.CreatedAt.Format(timeLayout),
		UpdatedTime: record.UpdatedAt.Format(timeLayout),

		Name:               record.Name,
		DisplayName:        record.DisplayName,
		IssuerURL:          record.IssuerURL,
		InternalURL:        record.InternalURL,
		ClientID:           record.ClientID,
		HasClientSecret:    len(record.ClientSecret) > 0,
		Scopes:             record.Scopes,
		RedirectURI:        record.RedirectURI,
		Enabled:            record.Enabled,
		AutoCreateUser:     record.ShouldAutoCreateUser(),
		DefaultRoleID:      record.DefaultRoleID,
		AutoBindByAccount:  record.AutoBindByAccount,
		AccountClaim:       record.AccountClaim,
		InsecureSkipVerify: record.InsecureSkipVerify,
		SortOrder:          record.SortOrder,
		Status:             record.Status,
		Message:            record.Message,
		CheckedTime:        formatTime(record.CheckedAt),
		BindCount:          bindCount,
	}
}

// boolPtr 构造独立的 bool 指针副本（避免模型字段与入参地址共享）。
func boolPtr(v bool) *bool { return &v }
