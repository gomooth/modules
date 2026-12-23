package oidc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/secrets"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/model"
	"server-api/modules/account/internal/oidc"
	"server-api/shared/audit"
	"server-api/testhelper"
)

// TestMain 手写形态（先例：含建表前置——RunMain 无 init 钩子）。进程
// 隔离派生库为空库，表存在假设不再成立——包级统一自建（helper 收敛
// 三处清单）。无数据库时跳过整包。
func TestMain(m *testing.M) {
	if err := testhelper.SetupTestWithDB(); err != nil {
		log.Printf("skip %s tests: setup failed: %v", "oidc", err)
		os.Exit(0)
	}
	dao.SetupAccountTablesForTest()
	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}

// ---- 测试辅助 ----

// testEncryptionKey 造一把合法密钥（32 字节重复 seed 的 base64，先例
// internal/secrets/secrets_test.go）。
func testEncryptionKey(seed byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32))
}

// withEncryptionKey 注入密钥并在用例结束复位（-count=2 幂等）。
func withEncryptionKey(t *testing.T) {
	t.Helper()
	t.Cleanup(secrets.ResetForTest)
	require.NoError(t, secrets.Init(testEncryptionKey(7)))
}

// withoutEncryptionKey 复位到「未配置」态：setup 已按配置注入密钥时也要能测
// 未配置分支；用例结束再次复位，避免污染同进程后续用例。
func withoutEncryptionKey(t *testing.T) {
	t.Helper()
	t.Cleanup(secrets.ResetForTest)
	secrets.ResetForTest()
}

// injectClient 把协议客户端工厂换成 FakeClient（用例结束还原默认工厂）。
func injectClient(t *testing.T, fake *oidc.FakeClient) {
	t.Helper()
	saved := ClientFactory
	ClientFactory = func() oidc.Client { return fake }
	t.Cleanup(func() { ClientFactory = saved })
}

// injectRoleHook 注入默认角色钩子替身（用例结束复位注册态）。
func injectRoleHook(t *testing.T, check func(ctx context.Context, roleID uint) (bool, error)) {
	t.Helper()
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{
		CheckDefaultRole: check,
		BindRole:         func(context.Context, uint, uint) error { return nil },
		IsSuper:          func(context.Context, uint) (bool, error) { return false, nil },
	})
	t.Cleanup(registry.ResetForTest)
}

// captureProducer 记录式假生产者：截获领域审计事件（mqhelper 测试注册形态，
// 先例 admin/user audit_test.go）。
type captureProducer struct {
	events []audit.Event
}

func (p *captureProducer) Start(context.Context) error    { return nil }
func (p *captureProducer) Shutdown(context.Context) error { return nil }
func (p *captureProducer) Produce(_ context.Context, _ string, message []byte, _ ...mq.ProduceOption) error {
	var ev audit.Event
	if err := json.Unmarshal(message, &ev); err != nil {
		return err
	}
	p.events = append(p.events, ev)
	return nil
}

func (p *captureProducer) ProduceBatch(context.Context, string, [][]byte, ...mq.ProduceOption) error {
	return nil
}

// captureAudit 打开领域审计并截获事件（用例结束还原配置、反注册假生产者）。
func captureAudit(t *testing.T) *captureProducer {
	t.Helper()

	const engine = "test-account-oidc-service-audit"
	producer := &captureProducer{}
	mqhelper.RegisterProducer(engine, func() (mq.IProducer, error) { return producer, nil })
	t.Cleanup(func() { mqhelper.UnregisterProducerForTest(engine) })

	cfg := global.Config()
	savedEngine, savedEnabled := cfg.Producer.Engine, cfg.Server.Admin.Audit.Enabled
	cfg.Producer.Engine, cfg.Server.Admin.Audit.Enabled = engine, true
	t.Cleanup(func() { cfg.Producer.Engine, cfg.Server.Admin.Audit.Enabled = savedEngine, savedEnabled })
	return producer
}

// asUser 以指定用户身份派生请求上下文（同 guard 链尾注入操作者的形态）。
func asUser(ctx context.Context, userID uint) context.Context {
	return audit.WithActor(ctx, audit.Actor{UserID: userID, Account: "tester"})
}

// oidcTestDB 取模块测试用连接。
func oidcTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	return db
}

// createProviderForTest 经 service 建一个身份源（默认停用、autoCreateUser=false，
// 免挂角色钩子；mutate 定制字段）。
func createProviderForTest(t *testing.T, ctx context.Context, name string, mutate func(*CreateProviderRequest)) *ProviderEntity {
	t.Helper()
	in := &CreateProviderRequest{
		Name:        name,
		DisplayName: name + " 显示名",
		IssuerURL:   "https://idp.example.test/realms/main",
		ClientID:    "client-id-" + name,
	}
	if mutate != nil {
		mutate(in)
	}
	entity, err := new(Service).CreateProvider(ctx, in)
	require.NoError(t, err)
	return entity
}

// cleanupProvider 用例结束清掉指定名字的身份源行（含软删，-count=2 幂等）。
func cleanupProvider(t *testing.T, names ...string) {
	t.Helper()
	db := oidcTestDB(t)
	t.Cleanup(func() {
		db.Unscoped().Where("name IN (?)", names).Delete(&model.OIDCProvider{})
	})
}

// createTestUser 直建本地用户行（users.account 唯一索引含软删行，账号全程唯一）。
func createTestUser(t *testing.T, db *gorm.DB, account, password string) *model.User {
	t.Helper()
	t.Cleanup(func() {
		db.Unscoped().Where("account = ?", account).Delete(&model.User{})
	})
	user := &model.User{
		Account:      account,
		Nickname:     account + "-nick",
		Password:     password,
		State:        1,
		CheckedGenre: uint8(attr.RoleUser),
	}
	require.NoError(t, db.Create(user).Error)
	return user
}

// createTestBind 直建绑定行（用例结束清理）。
func createTestBind(t *testing.T, db *gorm.DB, providerID, userID uint, subject string) *model.OIDCAccountBind {
	t.Helper()
	bind := &model.OIDCAccountBind{
		ProviderID: providerID,
		UserID:     userID,
		Subject:    subject,
		Username:   "sub-" + subject,
	}
	require.NoError(t, db.Create(bind).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("id = ?", bind.ID).Delete(&model.OIDCAccountBind{})
	})
	return bind
}

// requireProviderRow 重读身份源行（断言落库状态用）。
func requireProviderRow(t *testing.T, ctx context.Context, id uint) *model.OIDCProvider {
	t.Helper()
	record, err := dao.NewOIDCProvider().First(ctx, id)
	require.NoError(t, err)
	return record
}

// discoveryFixture 一份成功的发现结果（端点齐全）。
func discoveryFixture(issuer string) *oidc.DiscoveryInfo {
	return &oidc.DiscoveryInfo{
		Issuer:                issuer,
		AuthorizationEndpoint: issuer + "/authorize",
		TokenEndpoint:         issuer + "/token",
		JWKSURI:               issuer + "/jwks",
		UserInfoEndpoint:      issuer + "/userinfo",
		Algorithms:            []string{"RS256"},
	}
}

// ---- 工厂与请求校验 ----

// TestClientFactorySingleton 默认工厂惰性单例：多次取同一实例（Provider
// 缓存属 Client 私有，实例不唯一缓存即失效）。
func TestClientFactorySingleton(t *testing.T) {
	a, b := ClientFactory(), ClientFactory()
	assert.Same(t, a, b, "默认工厂应返回同一协议客户端实例")
}

// TestRequestValidate 请求校验：必填、长度、枚举、internalUrl 形态。
func TestRequestValidate(t *testing.T) {
	valid := func() *CreateProviderRequest {
		return &CreateProviderRequest{
			Name:        "gitea",
			DisplayName: "Gitea",
			IssuerURL:   "https://idp.example.test/",
			ClientID:    "client-id",
		}
	}

	t.Run("合法请求通过", func(t *testing.T) {
		assert.NoError(t, valid().Validate())
	})

	t.Run("internalUrl 带路径拒绝", func(t *testing.T) {
		in := valid()
		in.InternalURL = "http://gitea:3000/sub"
		assert.Error(t, in.Validate())
	})

	t.Run("internalUrl 仅主机放行", func(t *testing.T) {
		in := valid()
		in.InternalURL = "http://gitea:3000"
		assert.NoError(t, in.Validate())
	})

	t.Run("issuerUrl 必填", func(t *testing.T) {
		in := valid()
		in.IssuerURL = "   "
		assert.Error(t, in.Validate())
	})

	t.Run("issuerUrl 仅 http/https", func(t *testing.T) {
		in := valid()
		in.IssuerURL = "ftp://idp.example.test"
		assert.Error(t, in.Validate())
	})

	t.Run("name 字符集与长度", func(t *testing.T) {
		in := valid()
		in.Name = "ok-name_1"
		assert.NoError(t, in.Validate())
		in.Name = "bad name"
		assert.Error(t, in.Validate())
		in.Name = strings.Repeat("a", 64)
		assert.Error(t, in.Validate())
	})

	t.Run("accountClaim 枚举白名单", func(t *testing.T) {
		in := valid()
		in.AccountClaim = "email"
		assert.NoError(t, in.Validate())
		in.AccountClaim = "nickname"
		assert.Error(t, in.Validate())
	})

	t.Run("绑定分页请求须带身份源", func(t *testing.T) {
		in := &PaginateBindingsRequest{}
		in.ProviderID = 3
		assert.NoError(t, in.Validate())
		in.ProviderID = 0
		assert.Error(t, in.Validate())
	})

	t.Run("回调请求 code 与 state 必填", func(t *testing.T) {
		assert.Error(t, (&CallbackRequest{Code: "c"}).Validate())
		assert.Error(t, (&CallbackRequest{State: "s"}).Validate())
		assert.NoError(t, (&CallbackRequest{Code: "c", State: "s"}).Validate())
	})

	t.Run("授权发起请求 redirectUri 可空（身份源可配固定回调地址）", func(t *testing.T) {
		assert.NoError(t, (&AuthorizeLoginRequest{}).Validate(), "登录发起：空回调地址放行（身份源可配固定值）")
		assert.NoError(t, (&AuthorizeLoginRequest{RedirectURI: "http://127.0.0.1:8088/auth/oidc/callback"}).Validate())
		assert.Error(t, (&AuthorizeBindRequest{}).Validate(), "绑定发起：身份源仍必填")
		assert.NoError(t, (&AuthorizeBindRequest{ProviderID: 1}).Validate(), "绑定发起：空回调地址放行")
		assert.NoError(t, (&AuthorizeBindRequest{ProviderID: 1, RedirectURI: "http://127.0.0.1:8088/auth/oidc/callback"}).Validate())
	})
}

// ---- 身份源创建与修改 ----

// TestProviderCreate 创建身份源：加密落库、响应与审计脱敏、重名与默认角色校验。
func TestProviderCreate(t *testing.T) {
	ctx := context.Background()

	t.Run("密钥加密落库且响应审计零泄露", func(t *testing.T) {
		withEncryptionKey(t)
		producer := captureAudit(t)
		const (
			name     = "prov-create-secret"
			plainPwd = "s3cret-plain&p<w>"
		)
		cleanupProvider(t, name)

		entity, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name:         name,
			DisplayName:  "带密钥身份源",
			IssuerURL:    "https://idp.example.test/realms/main/",
			ClientID:     "cid",
			ClientSecret: plainPwd,
			InternalURL:  "http://gitea:3000",
		})
		require.NoError(t, err)

		// 落库为密文（enc:v1: 前缀），且可解回原文
		row := requireProviderRow(t, ctx, entity.ID)
		require.NotEqual(t, plainPwd, row.ClientSecret, "明文绝不落库")
		assert.True(t, strings.HasPrefix(row.ClientSecret, "enc:v1:"), "落库应为平台密文形态: %s", row.ClientSecret)
		got, err := secrets.Decrypt(row.ClientSecret)
		require.NoError(t, err)
		assert.Equal(t, plainPwd, got)

		// 响应实体零泄露：只有 hasClientSecret 布尔
		assert.True(t, entity.HasClientSecret)
		raw, err := json.Marshal(entity)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), plainPwd, "响应不得含明文")
		assert.NotContains(t, string(raw), row.ClientSecret, "响应不得含密文")

		// 审计事件产出且脱敏
		require.Len(t, producer.events, 1)
		ev := producer.events[0]
		assert.Equal(t, "oidc_provider", ev.ObjectType)
		assert.Equal(t, actionProviderCreate, ev.ActionType)
		assert.Equal(t, fmt.Sprintf("%d", entity.ID), ev.ObjectID)
		rawAfter, err := json.Marshal(ev.After)
		require.NoError(t, err)
		assert.NotContains(t, string(rawAfter), plainPwd, "审计快照不得含明文")
		assert.NotContains(t, string(rawAfter), row.ClientSecret, "审计快照不得含密文")
	})

	t.Run("加密密钥未配置传密文报11023", func(t *testing.T) {
		withoutEncryptionKey(t)
		const name = "prov-create-nokey"
		cleanupProvider(t, name)

		_, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name:         name,
			DisplayName:  "无密钥身份源",
			IssuerURL:    "https://idp.example.test",
			ClientID:     "cid",
			ClientSecret: "plain",
		})
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCSecretKeyNotConfigured), "实际: %v", err)

		// 行未落库
		_, ferr := dao.NewOIDCProvider().FirstByName(ctx, name)
		assert.Error(t, ferr, "被拒的创建不应残留半截数据")
	})

	t.Run("空密钥无需加密配置", func(t *testing.T) {
		withoutEncryptionKey(t)
		const name = "prov-create-public"
		cleanupProvider(t, name)

		entity, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "Public Client", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		require.NoError(t, err, "Public Client 不带密钥：未配置加密也应可保存")
		assert.False(t, entity.HasClientSecret)
	})

	t.Run("重名报11020", func(t *testing.T) {
		const name = "prov-create-dup"
		cleanupProvider(t, name)
		createProviderForTest(t, ctx, name, nil)

		_, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "第二个", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNameExists), "实际: %v", err)
	})

	t.Run("issuerUrl 保留末尾斜杠原样", func(t *testing.T) {
		const name = "prov-create-slash"
		cleanupProvider(t, name)

		entity, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "斜杠", IssuerURL: "https://idp.example.test/realms/main/", ClientID: "cid",
		})
		require.NoError(t, err)
		assert.Equal(t, "https://idp.example.test/realms/main/", entity.IssuerURL, "末尾斜杠不得剥离")
		row := requireProviderRow(t, ctx, entity.ID)
		assert.Equal(t, "https://idp.example.test/realms/main/", row.IssuerURL)
	})

	t.Run("issuerUrl 去首尾空白", func(t *testing.T) {
		const name = "prov-create-trim"
		cleanupProvider(t, name)

		entity, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "空白", IssuerURL: "  https://idp.example.test  ", ClientID: "cid",
		})
		require.NoError(t, err)
		assert.Equal(t, "https://idp.example.test", entity.IssuerURL, "仅去首尾空白，不改其余")
	})

	t.Run("默认角色未注入钩子报11034", func(t *testing.T) {
		registry.ResetForTest() // 用例不注入钩子：进程默认态即未注入
		const name = "prov-create-role-none"
		cleanupProvider(t, name)

		_, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "无钩子", IssuerURL: "https://idp.example.test", ClientID: "cid",
			AutoCreateUser: true, DefaultRoleID: 3,
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCDefaultRoleInvalid), "未注入钩子应拒绝，实际: %v", err)
	})

	t.Run("默认角色禁用或不存在或super报11034", func(t *testing.T) {
		injectRoleHook(t, func(_ context.Context, roleID uint) (bool, error) {
			// 3=禁用、4=不存在、5=super 均不过；9=合法
			return roleID == 9, nil
		})
		const name = "prov-create-role-bad"
		cleanupProvider(t, name)

		svc := new(Service)
		for _, roleID := range []uint{3, 4, 5} {
			_, err := svc.CreateProvider(ctx, &CreateProviderRequest{
				Name: name, DisplayName: "坏角色", IssuerURL: "https://idp.example.test", ClientID: "cid",
				AutoCreateUser: true, DefaultRoleID: roleID,
			})
			assert.True(t, xerror.IsXCode(err, moecode.OIDCDefaultRoleInvalid), "roleID=%d 实际: %v", roleID, err)
		}

		// 合法角色可创建
		entity, err := svc.CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "好角色", IssuerURL: "https://idp.example.test", ClientID: "cid",
			AutoCreateUser: true, DefaultRoleID: 9,
		})
		require.NoError(t, err)
		assert.Equal(t, uint(9), entity.DefaultRoleID)
	})

	t.Run("默认角色校验出错按11034拒绝", func(t *testing.T) {
		injectRoleHook(t, func(context.Context, uint) (bool, error) {
			return false, errors.New("rbac db down")
		})
		const name = "prov-create-role-err"
		cleanupProvider(t, name)

		_, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "钩子报错", IssuerURL: "https://idp.example.test", ClientID: "cid",
			AutoCreateUser: true, DefaultRoleID: 9,
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCDefaultRoleInvalid), "fail-secure，实际: %v", err)
	})

	t.Run("关闭自动建号跳过角色校验", func(t *testing.T) {
		registry.ResetForTest() // 无钩子
		const name = "prov-create-norole"
		cleanupProvider(t, name)

		entity, err := new(Service).CreateProvider(ctx, &CreateProviderRequest{
			Name: name, DisplayName: "手动绑定", IssuerURL: "https://idp.example.test", ClientID: "cid",
			AutoCreateUser: false, DefaultRoleID: 0,
		})
		require.NoError(t, err, "autoCreateUser=false 不需要默认角色")
		assert.False(t, entity.AutoCreateUser)
		// 库态同样为 false（模型 *bool 单次 INSERT 直接落库，无需额外回写）
		row := requireProviderRow(t, ctx, entity.ID)
		assert.False(t, row.ShouldAutoCreateUser(), "显式关闭自动建号必须真正落库")
	})
}

// TestProviderUpdate 修改身份源：留空密钥保留原密文、换新密钥、角色校验与审计。
func TestProviderUpdate(t *testing.T) {
	ctx := context.Background()
	svc := new(Service)

	t.Run("clientSecret 留空保留原密文", func(t *testing.T) {
		withEncryptionKey(t)
		const name = "prov-update-keep"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, func(in *CreateProviderRequest) {
			in.ClientSecret = "old-plain"
		})
		oldCipher := requireProviderRow(t, ctx, entity.ID).ClientSecret

		updated, err := svc.UpdateProvider(ctx, entity.ID, &ModifyProviderRequest{
			Name:         name,
			DisplayName:  "改了显示名",
			IssuerURL:    "https://idp.example.test/other",
			ClientID:     "cid-new",
			ClientSecret: "", // 留空=保留原密文
			Scopes:       "openid profile",
		})
		require.NoError(t, err)
		assert.True(t, updated.HasClientSecret, "留空不等于清空密钥")
		assert.Equal(t, "改了显示名", updated.DisplayName)

		row := requireProviderRow(t, ctx, entity.ID)
		assert.Equal(t, oldCipher, row.ClientSecret, "密文应原样保留")
		assert.Equal(t, "cid-new", row.ClientID)
		assert.Equal(t, "openid profile", row.Scopes)
	})

	t.Run("clientSecret 传新值覆盖并重加密", func(t *testing.T) {
		withEncryptionKey(t)
		const name = "prov-update-rotate"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, func(in *CreateProviderRequest) {
			in.ClientSecret = "old-plain"
		})
		oldCipher := requireProviderRow(t, ctx, entity.ID).ClientSecret

		_, err := svc.UpdateProvider(ctx, entity.ID, &ModifyProviderRequest{
			Name: name, DisplayName: "轮换", IssuerURL: "https://idp.example.test", ClientID: "cid",
			ClientSecret: "new-plain",
		})
		require.NoError(t, err)

		row := requireProviderRow(t, ctx, entity.ID)
		assert.NotEqual(t, oldCipher, row.ClientSecret, "新密文应覆盖旧密文")
		got, derr := secrets.Decrypt(row.ClientSecret)
		require.NoError(t, derr)
		assert.Equal(t, "new-plain", got)
	})

	t.Run("未配置密钥时更新带密文报11023", func(t *testing.T) {
		withoutEncryptionKey(t)
		const name = "prov-update-nokey"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, nil) // 空密钥可建

		_, err := svc.UpdateProvider(ctx, entity.ID, &ModifyProviderRequest{
			Name: name, DisplayName: "补密钥", IssuerURL: "https://idp.example.test", ClientID: "cid",
			ClientSecret: "plain",
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCSecretKeyNotConfigured), "实际: %v", err)
	})

	t.Run("自动建号默认角色报11034", func(t *testing.T) {
		const name = "prov-update-role"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, nil)

		// 未注入钩子
		_, err := svc.UpdateProvider(ctx, entity.ID, &ModifyProviderRequest{
			Name: name, DisplayName: "开自动建号", IssuerURL: "https://idp.example.test", ClientID: "cid",
			AutoCreateUser: true, DefaultRoleID: 3,
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCDefaultRoleInvalid), "实际: %v", err)

		// 钩子裁决不过
		injectRoleHook(t, func(context.Context, uint) (bool, error) { return false, nil })
		_, err = svc.UpdateProvider(ctx, entity.ID, &ModifyProviderRequest{
			Name: name, DisplayName: "开自动建号", IssuerURL: "https://idp.example.test", ClientID: "cid",
			AutoCreateUser: true, DefaultRoleID: 3,
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCDefaultRoleInvalid), "实际: %v", err)
	})

	t.Run("改名撞重名报11020", func(t *testing.T) {
		const (
			nameA = "prov-update-rename-a"
			nameB = "prov-update-rename-b"
		)
		cleanupProvider(t, nameA, nameB)
		a := createProviderForTest(t, ctx, nameA, nil)
		b := createProviderForTest(t, ctx, nameB, nil)

		_, err := svc.UpdateProvider(ctx, b.ID, &ModifyProviderRequest{
			Name: nameA, DisplayName: "b", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNameExists), "实际: %v", err)

		// 改回自己的名字不算撞名
		_, err = svc.UpdateProvider(ctx, a.ID, &ModifyProviderRequest{
			Name: nameA, DisplayName: "a 改显示名", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		require.NoError(t, err)
	})

	t.Run("改名Save撞唯一索引兜底报11020", func(t *testing.T) {
		// 查重（未命中）与 Save 之间的并发窗口：对手抢注目标名——Save 撞
		// uk_oidc_providers_name 唯一索引，兜底转 11020 而非裸 500
		const (
			nameA  = "prov-update-race-a"
			target = "prov-update-race-new"
		)
		cleanupProvider(t, nameA, target)
		a := createProviderForTest(t, ctx, nameA, nil)

		beforeUpdateProviderSaveHook = func(ctx context.Context) {
			comp := &model.OIDCProvider{
				Name:        target,
				DisplayName: "并发抢注",
				IssuerURL:   "https://idp.example.test",
				ClientID:    "cid-race",
			}
			require.NoError(t, oidcTestDB(t).Create(comp).Error)
		}
		t.Cleanup(func() {
			beforeUpdateProviderSaveHook = nil
			oidcTestDB(t).Unscoped().Where("name = ?", target).Delete(&model.OIDCProvider{})
		})

		_, err := svc.UpdateProvider(ctx, a.ID, &ModifyProviderRequest{
			Name: target, DisplayName: "改名", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNameExists), "Save 撞唯一索引应兜底 11020: %v", err)

		// 原行未被改坏（保存失败不落半截数据）
		row := requireProviderRow(t, ctx, a.ID)
		assert.Equal(t, nameA, row.Name)
	})

	t.Run("审计产出 before/after 且脱敏", func(t *testing.T) {
		withEncryptionKey(t)
		const name = "prov-update-audit"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, func(in *CreateProviderRequest) {
			in.ClientSecret = "audit-plain"
		})

		producer := captureAudit(t)
		_, err := svc.UpdateProvider(ctx, entity.ID, &ModifyProviderRequest{
			Name: name, DisplayName: "审计后", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		require.NoError(t, err)

		require.Len(t, producer.events, 1)
		ev := producer.events[0]
		assert.Equal(t, "oidc_provider", ev.ObjectType)
		assert.Equal(t, actionProviderUpdate, ev.ActionType)
		assert.Equal(t, fmt.Sprintf("%d", entity.ID), ev.ObjectID)

		rawBefore, err := json.Marshal(ev.Before)
		require.NoError(t, err)
		rawAfter, err := json.Marshal(ev.After)
		require.NoError(t, err)
		for _, raw := range [][]byte{rawBefore, rawAfter} {
			assert.NotContains(t, string(raw), "audit-plain", "审计快照不得含明文")
		}
		var before, after map[string]any
		require.NoError(t, json.Unmarshal(rawBefore, &before))
		require.NoError(t, json.Unmarshal(rawAfter, &after))
		assert.Equal(t, true, before["hasClientSecret"], "before 应带脱敏布尔")
		assert.Equal(t, true, after["hasClientSecret"])
		assert.Equal(t, "审计后", after["displayName"])
	})

	t.Run("不存在的身份源报11021", func(t *testing.T) {
		_, err := svc.UpdateProvider(ctx, 987654321, &ModifyProviderRequest{
			Name: "ghost", DisplayName: "x", IssuerURL: "https://idp.example.test", ClientID: "cid",
		})
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
	})
}

// TestProviderTestConnection 测试连接：Discover 成功/失败都写回状态三字段。
func TestProviderTestConnection(t *testing.T) {
	ctx := context.Background()
	svc := new(Service)

	t.Run("成功写回ok并返回端点摘要", func(t *testing.T) {
		const name = "prov-test-ok"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, func(in *CreateProviderRequest) {
			in.InternalURL = "http://gitea:3000"
			in.Scopes = "openid profile email"
			in.InsecureSkipVerify = true
		})
		fake := &oidc.FakeClient{DiscoverVal: discoveryFixture("https://idp.example.test")}
		injectClient(t, fake)

		// 先读一次行：TestProvider 内部 First 读到的是同一份库态，缓存键据此可预期
		//（探测后 Save 会推进 UpdatedAt，事后再读就对不上了）
		before := requireProviderRow(t, ctx, entity.ID)
		expectKey := fmt.Sprintf("%d:%d", before.ID, before.UpdatedAt.UnixNano())

		result, err := svc.TestProvider(ctx, entity.ID)
		require.NoError(t, err)
		assert.Equal(t, "ok", result.Status)
		assert.Empty(t, result.Message, "成功时说明应为空")
		assert.NotEmpty(t, result.CheckedTime)
		assert.Equal(t, "https://idp.example.test", result.Issuer)
		assert.Equal(t, "https://idp.example.test/token", result.TokenEndpoint)
		assert.Equal(t, "https://idp.example.test/authorize", result.AuthorizationEndpoint)
		assert.Equal(t, []string{"RS256"}, result.Algorithms)

		// 落库状态三字段
		row := requireProviderRow(t, ctx, entity.ID)
		assert.Equal(t, "ok", row.Status)
		assert.Empty(t, row.Message)
		require.NotNil(t, row.CheckedAt)

		// 协议层拿到的是配置快照：缓存键随 UpdatedAt、issuer 原样、internal_url 带出
		require.Len(t, fake.DiscoverCalls, 1)
		cfg := fake.DiscoverCalls[0].Cfg
		assert.Equal(t, expectKey, cfg.CacheKey)
		assert.Equal(t, row.IssuerURL, cfg.IssuerURL)
		assert.Equal(t, "http://gitea:3000", cfg.InternalURL)
		assert.True(t, cfg.InsecureSkipVerify)
		assert.Equal(t, []string{"openid", "profile", "email"}, cfg.Scopes)
	})

	t.Run("失败写回error并返回明确错误", func(t *testing.T) {
		const name = "prov-test-err"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, nil)
		fake := &oidc.FakeClient{DiscoverErr: errors.New("connection refused")}
		injectClient(t, fake)

		result, err := svc.TestProvider(ctx, entity.ID)
		require.Error(t, err, "失败要返回明确错误让前端展示原因")
		assert.Nil(t, result)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCExchangeFailed), "实际: %v", err)
		assert.Contains(t, err.Error(), "connection refused", "错误应携带探测失败原因")

		row := requireProviderRow(t, ctx, entity.ID)
		assert.Equal(t, "error", row.Status)
		assert.Contains(t, row.Message, "connection refused", "失败原因应落库供列表页展示")
		require.NotNil(t, row.CheckedAt)
	})

	t.Run("不存在的身份源报11021", func(t *testing.T) {
		_, err := svc.TestProvider(ctx, 987654321)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
	})
}

// TestProviderDelete 删除身份源：有绑定拒删、解绑后可删且同名可重建。
func TestProviderDelete(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)

	t.Run("存在绑定拒删11024", func(t *testing.T) {
		const name = "prov-delete-bound"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, nil)
		user := createTestUser(t, db, "prov_delete_bound_user", "")
		createTestBind(t, db, entity.ID, user.ID, "sub-delete-bound")

		err := svc.DeleteProvider(ctx, entity.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderHasBindings), "实际: %v", err)

		_, ferr := dao.NewOIDCProvider().First(ctx, entity.ID)
		assert.NoError(t, ferr, "拒删后身份源应仍在")
	})

	t.Run("解绑后可删且删后同名可重建", func(t *testing.T) {
		producer := captureAudit(t)
		const name = "prov-delete-recreate"
		cleanupProvider(t, name)
		entity := createProviderForTest(t, ctx, name, nil)
		user := createTestUser(t, db, "prov_delete_recreate_user", "")
		bind := createTestBind(t, db, entity.ID, user.ID, "sub-delete-recreate")

		_, err := dao.NewOIDCAccountBind().Delete(ctx, bind.ID)
		require.NoError(t, err)

		require.NoError(t, svc.DeleteProvider(ctx, entity.ID))
		_, ferr := dao.NewOIDCProvider().First(ctx, entity.ID)
		assert.True(t, xerror.IsXCode(ferr, xcode.DBRecordNotFound), "删除后应不可见: %v", ferr)

		// 同名可重建（软删行不再拦）
		reborn := createProviderForTest(t, ctx, name, nil)
		assert.NotEqual(t, entity.ID, reborn.ID)

		// 删除的审计事件
		found := false
		for _, ev := range producer.events {
			if ev.ActionType == actionProviderDelete && ev.ObjectID == fmt.Sprintf("%d", entity.ID) {
				found = true
			}
		}
		assert.True(t, found, "删除应产出审计事件，实际: %+v", producer.events)
	})

	t.Run("不存在的身份源报11021", func(t *testing.T) {
		err := svc.DeleteProvider(ctx, 987654321)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
	})
}

// ---- 列表与详情 ----

// TestProviderListAndDetail 管理列表/详情/公开列表：脱敏、绑定数与排序。
func TestProviderListAndDetail(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)
	withEncryptionKey(t)

	const (
		nameA = "prov-list-a"
		nameB = "prov-list-b"
		nameC = "prov-list-c"
		nameD = "prov-list-d"
	)
	cleanupProvider(t, nameA, nameB, nameC, nameD)
	a := createProviderForTest(t, ctx, nameA, func(in *CreateProviderRequest) {
		in.Enabled = true
		in.ClientSecret = "secret-a"
	})
	b := createProviderForTest(t, ctx, nameB, nil)
	// c/d 两个启用源钉公开列表全序：sort_order ASC 优先（c 的 10 垫底）、
	// 同序 id ASC（d 建在 a 后、同序 0，若按 id 倒序 d 会排到 a 前）
	c := createProviderForTest(t, ctx, nameC, func(in *CreateProviderRequest) {
		in.Enabled = true
		in.SortOrder = 10
	})
	d := createProviderForTest(t, ctx, nameD, func(in *CreateProviderRequest) {
		in.Enabled = true
	})
	user := createTestUser(t, db, "prov_list_user", "")
	createTestBind(t, db, b.ID, user.ID, "sub-list-b")

	t.Run("管理列表带绑定数与脱敏布尔", func(t *testing.T) {
		entities, err := svc.ListProviders(ctx)
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(entities), 2)

		// 默认 id 倒序（列表默认倒序铁律）：后建的 b 在前
		assert.Greater(t, entities[0].ID, entities[len(entities)-1].ID, "默认应按 id 倒序")

		var gotA, gotB *ProviderEntity
		for _, e := range entities {
			switch e.Name {
			case nameA:
				gotA = e
			case nameB:
				gotB = e
			}
		}
		require.NotNil(t, gotA)
		require.NotNil(t, gotB)
		assert.True(t, gotA.HasClientSecret)
		assert.False(t, gotB.HasClientSecret)
		assert.Equal(t, int64(0), gotA.BindCount)
		assert.Equal(t, int64(1), gotB.BindCount)

		// 全列表零密钥泄露
		raw, err := json.Marshal(entities)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "secret-a")
	})

	t.Run("详情不返回密钥", func(t *testing.T) {
		entity, err := svc.GetProvider(ctx, a.ID)
		require.NoError(t, err)
		assert.True(t, entity.HasClientSecret)
		raw, err := json.Marshal(entity)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "secret-a")
		assert.Equal(t, nameA, entity.Name)
	})

	t.Run("详情不存在报11021", func(t *testing.T) {
		_, err := svc.GetProvider(ctx, 987654321)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
	})

	t.Run("公开列表只含启用项且按展示序全序", func(t *testing.T) {
		// b 建时未启用：公开列表=启用源按 sort_order ASC, id ASC 全序
		//（a/d 同序 0 按 id 正序 a 在前；c 序 10 垫底——id 倒序则会是 d/c 颠倒）
		pub, err := svc.ListPublicProviders(ctx)
		require.NoError(t, err)
		require.Len(t, pub, 3)
		names := []string{pub[0].Name, pub[1].Name, pub[2].Name}
		assert.Equal(t, []string{nameA, nameD, nameC}, names, "应为 sort_order ASC, id ASC 全序")
		assert.Equal(t, []uint{a.ID, d.ID, c.ID}, []uint{pub[0].ID, pub[1].ID, pub[2].ID})

		raw, err := json.Marshal(pub)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "clientId", "公开列表不得含 clientId 等配置细节")
		assert.NotContains(t, string(raw), "issuerUrl")
		assert.NotContains(t, string(raw), "bindCount")
	})
}

// ---- 绑定管理 ----

// TestBindingMyBindings 个人绑定页：启用身份源全集 × 当前用户绑定状态。
func TestBindingMyBindings(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)

	const (
		nameEnabled  = "prov-my-enabled"
		nameDisabled = "prov-my-disabled"
	)
	cleanupProvider(t, nameEnabled, nameDisabled)
	p1 := createProviderForTest(t, ctx, nameEnabled, func(in *CreateProviderRequest) {
		in.Enabled = true
	})
	p2 := createProviderForTest(t, ctx, nameDisabled, nil) // 未启用：不出现在个人绑定页

	userNoPwd := createTestUser(t, db, "prov_my_no_pwd", "")
	userWithPwd := createTestUser(t, db, "prov_my_with_pwd", "hashed-pwd")

	bind := createTestBind(t, db, p1.ID, userNoPwd.ID, "sub-my-no-pwd")

	t.Run("无密码单绑定：bound 与 canUnbind=false", func(t *testing.T) {
		resp, err := svc.MyBindings(ctx, userNoPwd.ID)
		require.NoError(t, err)
		assert.False(t, resp.HasPassword)

		require.Len(t, resp.Items, 1, "停用身份源不出现在个人绑定页")
		item1 := resp.Items[0]
		assert.Equal(t, p1.ID, item1.ProviderID)
		assert.Equal(t, nameEnabled, item1.Name)
		assert.True(t, item1.Bound)
		require.NotNil(t, item1.Binding)
		assert.Equal(t, bind.Subject, item1.Binding.Subject)
		assert.False(t, item1.HasPassword)
		assert.False(t, item1.CanUnbind, "无密码且仅剩 1 条绑定不可解绑")
	})

	t.Run("停用源绑定不计入登录方式：canUnbind=false", func(t *testing.T) {
		createTestBind(t, db, p2.ID, userNoPwd.ID, "sub-my-no-pwd-2")
		// p2 未启用：停用源登录不可达，其绑定不构成「剩余登录方式」——
		// 唯一的启用源绑定不可解绑（防锁死按可达登录方式判定）
		resp, err := svc.MyBindings(ctx, userNoPwd.ID)
		require.NoError(t, err)
		require.Len(t, resp.Items, 1)
		assert.False(t, resp.Items[0].CanUnbind, "停用源绑定不得充当剩余登录方式")
	})

	t.Run("有密码单绑定：canUnbind=true", func(t *testing.T) {
		createTestBind(t, db, p1.ID, userWithPwd.ID, "sub-my-with-pwd")
		resp, err := svc.MyBindings(ctx, userWithPwd.ID)
		require.NoError(t, err)
		assert.True(t, resp.HasPassword)
		require.Len(t, resp.Items, 1)
		assert.True(t, resp.Items[0].CanUnbind, "有本地密码即可解绑")
	})
}

// TestUnbindMine 自助解绑：防锁死保护、归属校验与审计。
func TestUnbindMine(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)

	t.Run("无密码仅剩1条绑定拒11029", func(t *testing.T) {
		const name = "prov-unbind-last"
		cleanupProvider(t, name)
		p := createProviderForTest(t, ctx, name, func(in *CreateProviderRequest) { in.Enabled = true })
		user := createTestUser(t, db, "prov_unbind_no_pwd", "")
		bind := createTestBind(t, db, p.ID, user.ID, "sub-unbind-last")

		err := svc.UnbindMine(ctx, user.ID, bind.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCUnbindLastAuth), "实际: %v", err)

		_, ferr := dao.NewOIDCAccountBind().First(ctx, bind.ID)
		assert.NoError(t, ferr, "被拒的解绑不应删行")
	})

	t.Run("无密码解绑唯一启用源绑定拒11029（停用源绑定不救）", func(t *testing.T) {
		const (
			nameOn  = "prov-unbind-lock-on"
			nameOff = "prov-unbind-lock-off"
		)
		cleanupProvider(t, nameOn, nameOff)
		pOn := createProviderForTest(t, ctx, nameOn, func(in *CreateProviderRequest) { in.Enabled = true })
		pOff := createProviderForTest(t, ctx, nameOff, nil) // 未启用
		user := createTestUser(t, db, "prov_unbind_lock", "")
		bindOn := createTestBind(t, db, pOn.ID, user.ID, "sub-unbind-lock-on")
		bindOff := createTestBind(t, db, pOff.ID, user.ID, "sub-unbind-lock-off")

		// 名下绑定共 2 条，但停用源那条不是可达登录方式：解掉唯一启用源绑定
		// 会锁死，必须拒绝（按「排除当前行后的启用源绑定数」判定）
		err := svc.UnbindMine(ctx, user.ID, bindOn.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCUnbindLastAuth), "实际: %v", err)
		_, ferr := dao.NewOIDCAccountBind().First(ctx, bindOn.ID)
		assert.NoError(t, ferr, "被拒的解绑不应删行")

		// 反向：解绑停用源的绑定不减少可达登录方式，放行
		require.NoError(t, svc.UnbindMine(ctx, user.ID, bindOff.ID), "解绑停用源绑定不受防锁死限制")
		_, ferr = dao.NewOIDCAccountBind().First(ctx, bindOff.ID)
		assert.True(t, xerror.IsXCode(ferr, xcode.DBRecordNotFound), "停用源绑定应已删除: %v", ferr)
	})

	t.Run("有密码可解绑并产出审计", func(t *testing.T) {
		const name = "prov-unbind-pwd"
		cleanupProvider(t, name)
		p := createProviderForTest(t, ctx, name, nil)
		user := createTestUser(t, db, "prov_unbind_with_pwd", "hashed-pwd")
		bind := createTestBind(t, db, p.ID, user.ID, "sub-unbind-pwd")

		producer := captureAudit(t) // 只截获解绑这一步的审计
		require.NoError(t, svc.UnbindMine(asUser(ctx, user.ID), user.ID, bind.ID))
		_, ferr := dao.NewOIDCAccountBind().First(ctx, bind.ID)
		assert.True(t, xerror.IsXCode(ferr, xcode.DBRecordNotFound), "解绑后应不可见: %v", ferr)

		require.Len(t, producer.events, 1)
		ev := producer.events[0]
		assert.Equal(t, "oidc_bind", ev.ObjectType)
		assert.Equal(t, actionBindUnbind, ev.ActionType)
		assert.Equal(t, fmt.Sprintf("%d", bind.ID), ev.ObjectID)
		assert.Equal(t, user.ID, ev.ActorID, "操作者取自请求上下文")
	})

	t.Run("无密码但有多条启用源绑定可解绑", func(t *testing.T) {
		const (
			name1 = "prov-unbind-multi-1"
			name2 = "prov-unbind-multi-2"
		)
		cleanupProvider(t, name1, name2)
		p1 := createProviderForTest(t, ctx, name1, func(in *CreateProviderRequest) { in.Enabled = true })
		p2 := createProviderForTest(t, ctx, name2, func(in *CreateProviderRequest) { in.Enabled = true })
		user := createTestUser(t, db, "prov_unbind_multi", "")
		bind1 := createTestBind(t, db, p1.ID, user.ID, "sub-unbind-multi-1")
		createTestBind(t, db, p2.ID, user.ID, "sub-unbind-multi-2")

		require.NoError(t, svc.UnbindMine(ctx, user.ID, bind1.ID), "还剩另一条可达登录方式，不构成锁死")
		count, err := dao.NewOIDCAccountBind().CountByUser(ctx, user.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(1), count)
	})

	t.Run("不能解绑他人记录按404形态拒绝", func(t *testing.T) {
		const name = "prov-unbind-foreign"
		cleanupProvider(t, name)
		p := createProviderForTest(t, ctx, name, nil)
		owner := createTestUser(t, db, "prov_unbind_owner", "")
		other := createTestUser(t, db, "prov_unbind_other", "")
		bind := createTestBind(t, db, p.ID, owner.ID, "sub-unbind-foreign")

		err := svc.UnbindMine(ctx, other.ID, bind.ID)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "归属不符按不存在折叠，实际: %v", err)

		_, ferr := dao.NewOIDCAccountBind().First(ctx, bind.ID)
		assert.NoError(t, ferr, "他人记录不应被删")
	})

	t.Run("绑定不存在报404形态", func(t *testing.T) {
		err := svc.UnbindMine(ctx, 1, 987654321)
		assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
	})
}

// TestAdminUnbind 管理员强制解绑：不受防锁死限制，产出审计。
func TestAdminUnbind(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)

	const name = "prov-admin-unbind"
	cleanupProvider(t, name)
	p := createProviderForTest(t, ctx, name, nil)
	admin := createTestUser(t, db, "prov_admin_user", "admin-pwd")
	victim := createTestUser(t, db, "prov_victim_user", "")
	bind := createTestBind(t, db, p.ID, victim.ID, "sub-admin-unbind")

	producer := captureAudit(t) // 只截获强制解绑这一步的审计
	// 无密码且仅剩 1 条绑定：管理员仍强制解绑
	require.NoError(t, svc.AdminUnbind(asUser(ctx, admin.ID), bind.ID))
	_, ferr := dao.NewOIDCAccountBind().First(ctx, bind.ID)
	assert.True(t, xerror.IsXCode(ferr, xcode.DBRecordNotFound), "强制解绑后应不可见: %v", ferr)

	require.Len(t, producer.events, 1)
	ev := producer.events[0]
	assert.Equal(t, "oidc_bind", ev.ObjectType)
	assert.Equal(t, actionBindAdminUnbind, ev.ActionType)
	assert.Equal(t, fmt.Sprintf("%d", bind.ID), ev.ObjectID)
	assert.Equal(t, admin.ID, ev.ActorID)

	// 绑定不存在报 404 形态
	err := svc.AdminUnbind(ctx, 987654321)
	assert.True(t, xerror.IsXCode(err, moecode.OIDCProviderNotFound), "实际: %v", err)
}

// TestProviderBindingPaginate 身份源绑定分页：默认 id DESC、附带本地用户信息。
func TestProviderBindingPaginate(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)

	const name = "prov-bind-paginate"
	cleanupProvider(t, name)
	p := createProviderForTest(t, ctx, name, nil)
	userA := createTestUser(t, db, "prov_paginate_user_a", "")
	userB := createTestUser(t, db, "prov_paginate_user_b", "pwd-b")
	userC := createTestUser(t, db, "prov_paginate_user_c", "")
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", userB.ID).Update("state", -1).Error)
	for i, u := range []*model.User{userA, userB, userC} {
		createTestBind(t, db, p.ID, u.ID, fmt.Sprintf("sub-paginate-%d", i))
	}

	t.Run("默认 id 倒序并附用户信息", func(t *testing.T) {
		in := &PaginateBindingsRequest{}
		in.ProviderID = p.ID
		in.Start, in.Limit = 0, 10
		entities, total, err := svc.PaginateProviderBindings(ctx, in)
		require.NoError(t, err)
		assert.Equal(t, uint(3), total)
		require.Len(t, entities, 3)
		assert.Greater(t, entities[0].ID, entities[1].ID, "默认应按 id 倒序")
		assert.Greater(t, entities[1].ID, entities[2].ID, "默认应按 id 倒序")

		for _, e := range entities {
			assert.Equal(t, p.ID, e.ProviderID)
			assert.Equal(t, name, e.ProviderName)
			assert.NotEmpty(t, e.UserAccount, "应关联本地用户账号")
			assert.NotEmpty(t, e.UserNickname)
			assert.NotEmpty(t, e.UserStateText)
		}
		// 被禁用用户的 state 被带出
		var foundDisabled bool
		for _, e := range entities {
			if e.UserID == userB.ID {
				foundDisabled = true
				assert.Equal(t, int8(-1), e.UserState)
			}
		}
		assert.True(t, foundDisabled)
	})

	t.Run("分页截取", func(t *testing.T) {
		in := &PaginateBindingsRequest{}
		in.ProviderID = p.ID
		in.Start, in.Limit = 1, 2
		entities, total, err := svc.PaginateProviderBindings(ctx, in)
		require.NoError(t, err)
		assert.Equal(t, uint(3), total)
		require.Len(t, entities, 2)
	})

	t.Run("关键词按本地账号命中", func(t *testing.T) {
		in := &PaginateBindingsRequest{}
		in.ProviderID = p.ID
		in.Start, in.Limit = 0, 10
		in.Keyword = "paginate_user_b"
		entities, total, err := svc.PaginateProviderBindings(ctx, in)
		require.NoError(t, err)
		assert.Equal(t, uint(1), total)
		require.Len(t, entities, 1)
		assert.Equal(t, userB.ID, entities[0].UserID)
	})

	t.Run("关键词按昵称命中", func(t *testing.T) {
		// 昵称与账号可区分：账号词命中不了这条，钉「nickname LIKE」独立生效
		require.NoError(t, db.Model(&model.User{}).
			Where("id = ?", userC.ID).Update("nickname", "绑页昵称独一份").Error)

		in := &PaginateBindingsRequest{}
		in.ProviderID = p.ID
		in.Start, in.Limit = 0, 10
		in.Keyword = "昵称独一份"
		entities, total, err := svc.PaginateProviderBindings(ctx, in)
		require.NoError(t, err)
		assert.Equal(t, uint(1), total)
		require.Len(t, entities, 1)
		assert.Equal(t, userC.ID, entities[0].UserID)
	})

	t.Run("关键词无命中返回空页", func(t *testing.T) {
		in := &PaginateBindingsRequest{}
		in.ProviderID = p.ID
		in.Start, in.Limit = 0, 10
		in.Keyword = "不存在的关键词"
		entities, total, err := svc.PaginateProviderBindings(ctx, in)
		require.NoError(t, err)
		assert.Zero(t, total)
		assert.Empty(t, entities)
	})

	t.Run("软删用户不命中", func(t *testing.T) {
		require.NoError(t, db.Delete(userC).Error) // 软删：bind 行仍在，EXISTS 过滤生效
		in := &PaginateBindingsRequest{}
		in.ProviderID = p.ID
		in.Start, in.Limit = 0, 10
		in.Keyword = "paginate_user_c"
		entities, total, err := svc.PaginateProviderBindings(ctx, in)
		require.NoError(t, err)
		assert.Zero(t, total, "软删用户的绑定不应被关键词命中")
		assert.Empty(t, entities)
	})

	t.Run("ProviderID 必填", func(t *testing.T) {
		_, _, err := svc.PaginateProviderBindings(ctx, &PaginateBindingsRequest{})
		assert.Error(t, err)
	})
}

// TestBindingListByUser 按用户查绑定：跨身份源带出身份源名。
func TestBindingListByUser(t *testing.T) {
	ctx := context.Background()
	db := oidcTestDB(t)
	svc := new(Service)

	const (
		name1 = "prov-user-bind-1"
		name2 = "prov-user-bind-2"
	)
	cleanupProvider(t, name1, name2)
	p1 := createProviderForTest(t, ctx, name1, nil)
	p2 := createProviderForTest(t, ctx, name2, nil)
	user := createTestUser(t, db, "prov_user_bind_user", "")
	createTestBind(t, db, p1.ID, user.ID, "sub-user-bind-1")
	createTestBind(t, db, p2.ID, user.ID, "sub-user-bind-2")

	entities, err := svc.ListUserBindings(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, entities, 2)
	// ListByUser 按绑定先后 id ASC
	assert.Less(t, entities[0].ID, entities[1].ID)
	byProvider := map[uint]*ProviderBindingEntity{}
	for _, e := range entities {
		byProvider[e.ProviderID] = e
	}
	assert.Equal(t, name1, byProvider[p1.ID].ProviderName)
	assert.Equal(t, name2, byProvider[p2.ID].ProviderName)
	assert.Equal(t, user.Account, entities[0].UserAccount)
}
