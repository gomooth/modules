package user

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	httmodel "github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	sharedaudit "server-api/shared/audit"
	"server-api/shared/ecode"
	"server-api/testhelper"
)

// TestMain 只负责收尾：建库由各库级用例按需执行（失败即跳过），纯单测在
// -short 档照跑；缺了收尾，派生库在非短档每跑一次漏一个。
func TestMain(m *testing.M) {
	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}

// setupDB 用例内建库：初始化测试环境并自建 account 全表（进程隔离派生库为
// 空库）。环境不可用时跳过当前用例——依赖数据库的用例各自调用，纯单测
// 不受影响。同时把管理端会话客户端顶替为 miniredis：改用户的禁用/降权
// 触发会写短期封禁标记，标记不得落共享 Redis 槽位——派生库自增 ID 每个测试
// 进程都从小号起，残留标记会误伤并行进程同号新用户（守卫链 401 假红）。
func setupDB(t *testing.T) {
	t.Helper()
	if err := testhelper.SetupTestWithDB(); err != nil {
		t.Skipf("skip user service tests: setup failed: %v", err)
	}
	dao.SetupAccountTablesForTest()
	setAdminSessionRedis(t)
}

// setAdminSessionRedis 用 miniredis 顶替管理端会话连接（踢下线标记的存取
// 装配，Register 覆盖在先注册），先前注册态经 t.Cleanup 还原。
func setAdminSessionRedis(t *testing.T) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	prev, prevErr := global.Redis().Get(global.RedisSessionAdmin)
	require.NoError(t, global.Redis().Register(global.RedisSessionAdmin, client))
	t.Cleanup(func() {
		if prevErr == nil {
			_ = global.Redis().Register(global.RedisSessionAdmin, prev)
		} else {
			_ = global.Redis().Unregister(global.RedisSessionAdmin)
		}
		_ = client.Close()
	})
}

// superActorCtx 带超管操作者身份的 ctx（固定主键 1：恒超管，不依赖库内角色行
// 与钩子）：管理端修改防线要求建超管、改超管目标、授 super 须由超管操作者
// 发起，经服务建超管/改超管的用例统一以它作为操作者。
func superActorCtx() context.Context {
	return sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 1, Account: "super-actor"})
}

func TestToEntity(t *testing.T) {
	loginAt := time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local)
	m := &model.VWUser{User: model.User{
		ID:           1,
		CheckedGenre: 3,
		Account:      "account_000001",
		Nickname:     "用户A",
		Gender:       attr.Gender(1),
		AvatarURL:    "https://example.com/a.png",
		Password:     "hashedpwd",
		State:        1,
		LastLoginAt:  &loginAt,
		LastLoginIP:  "192.168.1.100",
		LastDriverNo: "drv-01",
		UserRoles:    []*model.UserRole{{Genre: 3}, {Genre: 5}},
		CreatedAt:    loginAt,
		UpdatedAt:    loginAt,
	}}
	e := toEntity(m)

	if e.ID != 1 {
		t.Errorf("ID = %d, want 1", e.ID)
	}
	if e.CreatedTime != "2026-12-01 10:30:00" {
		t.Errorf("CreatedTime = %q, want 2026-12-01 10:30:00", e.CreatedTime)
	}
	if e.UpdatedTime != "2026-12-01 10:30:00" {
		t.Errorf("UpdatedTime = %q, want 2026-12-01 10:30:00", e.UpdatedTime)
	}
	if e.CheckedGenre != 3 {
		t.Errorf("CheckedGenre = %d, want 3", e.CheckedGenre)
	}
	if e.Account != "account_000001" {
		t.Errorf("Account = %q, want account_000001", e.Account)
	}
	if e.Nickname != "用户A" {
		t.Errorf("Nickname = %q, want 用户A", e.Nickname)
	}
	if e.Gender != 1 {
		t.Errorf("Gender = %d, want 1", e.Gender)
	}
	if e.GenderText != "男" {
		t.Errorf("GenderText = %q, want 男", e.GenderText)
	}
	if e.AvatarURL != "https://example.com/a.png" {
		t.Errorf("AvatarURL = %q, want https://example.com/a.png", e.AvatarURL)
	}
	if !e.HasPassword {
		t.Errorf("HasPassword = false, want true")
	}
	if e.State != 1 {
		t.Errorf("State = %d, want 1", e.State)
	}
	if e.StateText != "有效" {
		t.Errorf("StateText = %q, want 有效", e.StateText)
	}
	if e.LastLoginTime != "2026-12-01 10:30:00" {
		t.Errorf("LastLoginTime = %q, want 2026-12-01 10:30:00", e.LastLoginTime)
	}
	if e.LastLoginIP != "192.168.1.100" {
		t.Errorf("LastLoginIP = %q, want 192.168.1.100", e.LastLoginIP)
	}
	if e.LastDriverNo != "drv-01" {
		t.Errorf("LastDriverNo = %q, want drv-01", e.LastDriverNo)
	}
	if !reflect.DeepEqual(e.Genres, []int8{0, 3, 5}) {
		t.Errorf("Genres = %v, want [0 3 5]", e.Genres)
	}
}

func TestToEntityNilLoginAt(t *testing.T) {
	e := toEntity(&model.VWUser{})
	if e.LastLoginTime != "" {
		t.Errorf("LastLoginTime = %q, want empty", e.LastLoginTime)
	}
	// 零值时间不判零（保持转换基线行为：零值格式化为零元时间串）
	if e.CreatedTime != "0001-01-01 00:00:00" {
		t.Errorf("CreatedTime = %q, want 0001-01-01 00:00:00", e.CreatedTime)
	}
}

// SECTION: 角色零值放行（管理端可表达纯 user 角色账号）

// TestRoleUserCrudLifecycle 管理端创建/修改纯 user 角色账号：genre 0
// （RoleUser）是合法角色不是「未选」哨兵——曾经被 genresFromRequest 过滤
// 丢弃导致不可建不可改（空切片被 DAO 拒绝/事务回滚）。空列表仍拒绝
// （防误清角色，语义不变）。
func TestRoleUserCrudLifecycle(t *testing.T) {
	setupDB(t)

	ctx := context.Background()
	db, _ := global.Database().Get("platform")
	account := "roleuser-crud-test@t.com"
	cleanup := func() {
		for _, acc := range []string{account, account + "2"} {
			removeUserByAccount(t, acc)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	svc := &Service{}

	// 创建纯 user 角色账号
	entity, err := svc.Create(ctx, &CreateRequest{
		Account:  account,
		Nickname: "角色零值测试",
		Password: "role-pass-123",
		Genres:   []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err, "genres=[0]（RoleUser）创建应成功")
	require.NotZero(t, entity.ID)

	var genres []int8
	require.NoError(t, db.Raw("SELECT genre FROM user_roles WHERE user_id = ? ORDER BY genre", entity.ID).Scan(&genres).Error)
	assert.Equal(t, []int8{int8(attr.RoleUser)}, genres, "落库角色应为 user（genre 0）")

	// 空 genres 仍拒绝（防误清角色）
	_, err = svc.Create(ctx, &CreateRequest{
		Account:  "roleuser-empty@t.com",
		Nickname: "空角色拒绝",
		Password: "role-pass-123",
		Genres:   nil,
	})
	require.Error(t, err, "空 genres 创建仍应被拒绝（语义不变）")

	// 双角色账号改回纯 user 角色
	pwdHash, err := userutil.Sum("dual-pass-123")
	require.NoError(t, err)
	require.NoError(t, dao.NewUser().Create(ctx, []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
		&model.User{Account: account + "2", Nickname: "双角色测试", Password: pwdHash,
			State: 1, CheckedGenre: uint8(attr.RoleSuper)},
		&model.UserStat{}))
	var id2 uint
	require.NoError(t, db.Raw("SELECT id FROM users WHERE account = ?", account+"2").Scan(&id2).Error)
	require.NotZero(t, id2)

	// 目标持 super 角色行：降权须经超管操作者发起
	_, err = svc.Modify(superActorCtx(), id2, &ModifyRequest{
		Account:  account + "2",
		Nickname: "双角色测试",
		State:    1,
		Genres:   []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err, "Modify genres=[0] 应成功（改回纯 user 角色）")
	var genres2 []int8
	require.NoError(t, db.Raw("SELECT genre FROM user_roles WHERE user_id = ? ORDER BY genre", id2).Scan(&genres2).Error)
	assert.Equal(t, []int8{int8(attr.RoleUser)}, genres2, "修改后角色应缩为仅 user")
}

// TestModifyRequestWithoutGenres 修改请求角色集校验：缺 genres 拒绝
// （角色按差集同步，空集即清空该用户全部角色）；纯 RoleUser（genre 0）合法放行。
func TestModifyRequestWithoutGenres(t *testing.T) {
	missing := &ModifyRequest{Account: "acc", Nickname: "n", State: 1}
	assert.Error(t, missing.Validate(), "缺 genres 的修改请求应被拒绝")

	pure := &ModifyRequest{Account: "acc", Nickname: "n", State: 1, Genres: []int8{0}}
	assert.NoError(t, pure.Validate(), "纯 RoleUser（genre 0）应放行")
}

// TestAdminPasswordMinLength 管理端建/改用户密码长度下限（对齐用户侧
// ≥6：同密码资产两端校验口径一致，admin 通道不再可落 1 位密码）。
func TestAdminPasswordMinLength(t *testing.T) {
	create := &CreateRequest{Account: "acc", Nickname: "n", Password: "123", Genres: []int8{0}}
	assert.Error(t, create.Validate(), "建用户短密码应被拒绝")

	modify := &ModifyRequest{Account: "acc", Nickname: "n", State: 1, Genres: []int8{0}, Password: "123"}
	assert.Error(t, modify.Validate(), "改用户短密码应被拒绝（密码非空时同口径）")

	modifySkip := &ModifyRequest{Account: "acc", Nickname: "n", State: 1, Genres: []int8{0}}
	assert.NoError(t, modifySkip.Validate(), "改用户不带密码（不修改）应放行")

	ok := &CreateRequest{Account: "acc", Nickname: "n", Password: "123456", Genres: []int8{0}}
	assert.NoError(t, ok.Validate(), "六位密码应放行")
}

// SECTION: 建用户 / 改用户响应与库内角色一致

// removeUserByAccount 按账号硬删测试用户及其角色、统计行（清理失败即用例失败）。
func removeUserByAccount(t *testing.T, account string) {
	t.Helper()
	require.NoError(t, dao.RemoveUserByAccountForTest(account))
}

// TestCreateResponseReflectsStoredGenres 创建响应的角色等于库内角色（含隐含的普通用户角色）。
func TestCreateResponseReflectsStoredGenres(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "resp-create-1")
	t.Cleanup(func() { removeUserByAccount(t, "resp-create-1") })

	got, err := new(Service).Create(superActorCtx(), &CreateRequest{
		Account: "resp-create-1", Password: "123456", Nickname: "n", Genres: []int8{int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.Equal(t, []int8{int8(attr.RoleUser), int8(attr.RoleSuper)}, got.Genres)
}

// TestModifyResponseReflectsStoredGenres 修改响应的角色等于修改后的库内角色。
func TestModifyResponseReflectsStoredGenres(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "resp-modify-1")
	t.Cleanup(func() { removeUserByAccount(t, "resp-modify-1") })

	ctx := superActorCtx()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "resp-modify-1", Password: "123456", Nickname: "n", Genres: []int8{int8(attr.RoleSuper)},
	})
	require.NoError(t, err)

	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "resp-modify-1", Nickname: "n", State: 1, Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, []int8{int8(attr.RoleUser)}, got.Genres)
}

// TestModifyAcceptsDuplicateGenres 重复角色值不撞唯一索引。
func TestModifyAcceptsDuplicateGenres(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "resp-dup-1")
	t.Cleanup(func() { removeUserByAccount(t, "resp-dup-1") })

	ctx := superActorCtx()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "resp-dup-1", Password: "123456", Nickname: "n", Genres: []int8{int8(attr.RoleSuper)},
	})
	require.NoError(t, err)

	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "resp-dup-1", Nickname: "n", State: 1,
		Genres: []int8{int8(attr.RoleSuper), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)

	db, _ := global.Database().Get("platform")
	var n int64
	require.NoError(t, db.Unscoped().Model(&model.UserRole{}).Where("user_id = ?", created.ID).Count(&n).Error)
	assert.EqualValues(t, 1, n, "user_roles 中该用户应恰 1 行")
}

// TestModifyRecalculatesCheckedGenre 修改用户后重算当前选择角色：现值仍在
// 新角色集内则保持，否则取新角色集的最大值（与建用户同口径）。
func TestModifyRecalculatesCheckedGenre(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "checked-genre-1")
	t.Cleanup(func() { removeUserByAccount(t, "checked-genre-1") })

	ctx := superActorCtx()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "checked-genre-1", Password: "123456", Nickname: "n",
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	require.Equal(t, uint8(attr.RoleSuper), created.CheckedGenre) // 建用户取最大值

	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "checked-genre-1", Nickname: "n", State: 1,
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(attr.RoleSuper), got.CheckedGenre, "现值仍在新角色集内应保持") // Modify Genres=[0,1]

	got, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "checked-genre-1", Nickname: "n", State: 1,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(attr.RoleUser), got.CheckedGenre, "现值不在新角色集内应取新角色集最大值") // Modify Genres=[0]

	stored, err := dao.NewVWUser().First(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, attr.RoleUser, stored.CurrentRole(), "降级后当前选择角色不应仍是超管")

	got, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "checked-genre-1", Nickname: "n", State: 1,
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(attr.RoleUser), got.CheckedGenre, "现值（普通用户）仍在新角色集内应保持，不被抬为超管") // 再 Modify Genres=[0,1]
}

// SECTION: 邮箱全链路（创建回显 / 修改三态 / 关键词搜索）

// TestCreateModifyEmailEndToEnd 邮箱创建与修改全链路：创建带 email 响应回显；
// 修改不带 email（nil）保留原值、传空串清空、传非空覆盖。
func TestCreateModifyEmailEndToEnd(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "email-e2e-1")
	t.Cleanup(func() { removeUserByAccount(t, "email-e2e-1") })

	ctx := context.Background()
	svc := new(Service)

	// 创建带 email → 响应回显
	got, err := svc.Create(ctx, &CreateRequest{
		Account: "email-e2e-1", Password: "123456", Nickname: "n",
		Email: "a@b.com", Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, "a@b.com", got.Email, "创建响应应回显邮箱")

	// Modify 不带 email（nil）→ 仍为原值
	got, err = svc.Modify(ctx, got.ID, &ModifyRequest{
		Account: "email-e2e-1", Nickname: "n2", State: 1,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, "a@b.com", got.Email, "修改不带 email 不得改动既有邮箱")

	// Modify email="" → 清空
	empty := ""
	got, err = svc.Modify(ctx, got.ID, &ModifyRequest{
		Account: "email-e2e-1", Nickname: "n3", State: 1,
		Email: &empty, Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Empty(t, got.Email, "email 传空串应清空邮箱")

	// Modify email="x@y" → 覆盖
	cover := "x@y"
	got, err = svc.Modify(ctx, got.ID, &ModifyRequest{
		Account: "email-e2e-1", Nickname: "n4", State: 1,
		Email: &cover, Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, "x@y", got.Email, "email 传非空值应覆盖")
}

// TestModifyEmailTriState 请求体不含 email 字段（in.Email == nil）→ 落库后
// email 不变：nil（不改）与空串（清空）是两种语义，不得合并。
func TestModifyEmailTriState(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "email-tri-1")
	t.Cleanup(func() { removeUserByAccount(t, "email-tri-1") })

	ctx := context.Background()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "email-tri-1", Password: "123456", Nickname: "n",
		Email: "keep@me.com", Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)

	// 请求不含 email 字段：Email 保持 nil
	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "email-tri-1", Nickname: "改昵称", State: 1,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, "keep@me.com", got.Email, "请求不含 email 字段时邮箱不得被改动")
}

// TestPaginateKeywordLiteralWildcard 关键词三列模糊的通配符字面量语义：
// keyword 中的 % 与 _ 按字面匹配（不展开为通配符）、! 不命中任何行；
// 普通子串命中账号。
func TestPaginateKeywordLiteralWildcard(t *testing.T) {
	setupDB(t)
	accounts := []string{"kw-alpha", "kw-boss", "kw-score"}
	for _, acc := range accounts {
		removeUserByAccount(t, acc)
	}
	t.Cleanup(func() {
		for _, acc := range accounts {
			removeUserByAccount(t, acc)
		}
	})

	ctx := context.Background()
	svc := new(Service)
	seed := []*CreateRequest{
		{Account: "kw-alpha", Password: "123456", Nickname: "阿尔法", Email: "alpha@x.com", Genres: []int8{int8(attr.RoleUser)}},
		{Account: "kw-boss", Password: "123456", Nickname: "100%boss", Email: "boss@x.com", Genres: []int8{int8(attr.RoleUser)}},
		{Account: "kw-score", Password: "123456", Nickname: "分数老板", Email: "under_score@x.com", Genres: []int8{int8(attr.RoleUser)}},
	}
	for _, in := range seed {
		_, err := svc.Create(ctx, in)
		require.NoError(t, err)
	}

	search := func(keyword string) []string {
		recs, _, err := svc.Paginate(ctx, &PaginateRequest{
			SearchRequest: httmodel.SearchRequest{Limit: 100},
			Keyword:       keyword,
		})
		require.NoError(t, err)
		matched := make([]string, 0, len(recs))
		for _, r := range recs {
			matched = append(matched, r.Account)
		}
		return matched
	}

	// "%"：只命中昵称含字面 % 的那个（不按通配符展开成全量）
	assert.Equal(t, []string{"kw-boss"}, search("%"), "keyword=%% 应按字面匹配，只命中昵称含 %% 的用户")

	// "_"：只命中邮箱含字面 _ 的那个（不按任意单字符展开）
	assert.Equal(t, []string{"kw-score"}, search("_"), "keyword=_ 应按字面匹配，只命中邮箱含 _ 的用户")

	// "!"：转义符自身不命中任何行
	assert.Empty(t, search("!"), "keyword=! 不应命中任何用户")

	// 普通子串命中账号
	assert.Equal(t, []string{"kw-alpha"}, search("kw-alp"), "keyword=kw-alp 应命中账号含该子串的用户")
}

// SECTION: 修改用户即时踢下线（禁用 / 重新启用 / 降权触发）

// TestModifyTriggersKickOnDisableAndDowngrade 修改触发踢下线：state 与角色
// 都不变的修改不打标；禁用（state 1→0）打短期封禁标记；重新启用（0→1）撤标；
// 持 super 角色的用户被移除 super（角色集缩水）同样打标——无状态 access
// 在寿命内不可吊销，封禁标记使其即时失效。
func TestModifyTriggersKickOnDisableAndDowngrade(t *testing.T) {
	setupDB(t) // 自带 miniredis 顶替管理端会话客户端（标记存取隔离在进程内）

	// 保留账号先落位：禁用路径只对普通超管成立（固定主键 1 不可禁用），须先于
	// 本用例的自增用户；超管目标的修改由超管操作者发起
	seedReservedID1User(t, "kick-reserved-1")
	ctx := superActorCtx()
	account := "kick-trigger-1"
	removeUserByAccount(t, account)
	t.Cleanup(func() { removeUserByAccount(t, account) })

	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: account, Password: "123456", Nickname: "踢下线触发",
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	require.NotZero(t, created.ID)
	assert.False(t, helper.IsAdminUserBlocked(ctx, created.ID), "前置：新用户不应有封禁标记")

	// Modify(state=1, genres 含 super)：无变化不打标
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "踢下线触发", State: 1,
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.False(t, helper.IsAdminUserBlocked(ctx, created.ID), "state 与角色均未变化的修改不应打封禁标记")

	// Modify(state=0)：禁用触发打标
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "踢下线触发", State: 0,
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.True(t, helper.IsAdminUserBlocked(ctx, created.ID), "禁用应打短期封禁标记")

	// Modify(state=1)：重新启用撤标
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "踢下线触发", State: 1,
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.False(t, helper.IsAdminUserBlocked(ctx, created.ID), "重新启用应撤销封禁标记")

	// Modify(state=1, genres 不含 super)：降权触发打标
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "踢下线触发", State: 1,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.True(t, helper.IsAdminUserBlocked(ctx, created.ID), "移除 super 角色应打短期封禁标记（降权即时失效）")
}

// TestModifyReenableWithDowngradeKeepsBlock 重启用合并降权保留封禁标记：
// 禁用且持 super 的用户被单次 Modify(state=1, genres 不含 super)「重启用并
// 降权」——踢下线优先、两分支互斥，解封不得把刚打的标记抵消（否则禁用前
// 签发的 access 在残余寿命内重新放行，封禁被静默撤销）。
func TestModifyReenableWithDowngradeKeepsBlock(t *testing.T) {
	setupDB(t) // 自带 miniredis 顶替管理端会话客户端（标记存取隔离在进程内）

	// 保留账号先落位（禁用路径只对普通超管成立）；超管目标的修改由超管操作者发起
	seedReservedID1User(t, "kick-merge-reserved-1")
	ctx := superActorCtx()
	account := "kick-merge-1"
	removeUserByAccount(t, account)
	t.Cleanup(func() { removeUserByAccount(t, account) })

	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: account, Password: "123456", Nickname: "重启用合并降权",
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)

	// 前置：先禁用（打标）
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "重启用合并降权", State: 0,
		Genres: []int8{int8(attr.RoleUser), int8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.True(t, helper.IsAdminUserBlocked(ctx, created.ID), "前置：禁用应已打封禁标记")

	// 单次 Modify 同时重启用并降权：标记必须保留
	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "重启用合并降权", State: 1,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.True(t, helper.IsAdminUserBlocked(ctx, created.ID), "重启用合并降权应保留封禁标记（踢下线优先）")
	assert.Equal(t, []int8{int8(attr.RoleUser)}, got.Genres, "角色应已降为纯 user")
}

// TestKickAdminSessionsDegradesWithoutRedis Redis 未装配的降级形态：禁用
// 修改不报错、正常返回实体（封禁标记与有状态清理静默跳过——登录与刷新
// 防线仍在数据库状态）。
func TestKickAdminSessionsDegradesWithoutRedis(t *testing.T) {
	setupDB(t)
	// 保留账号先落位：禁用路径只对普通用户成立（固定主键 1 不可禁用），须先于
	// 本用例的自增用户
	seedReservedID1User(t, "kick-noredis-reserved-1")
	// 模拟会话 Redis 未装配（未注册即 disabled），先前注册态经 t.Cleanup 还原
	prevAdmin, prevErr := global.Redis().Get(global.RedisSessionAdmin)
	_ = global.Redis().Unregister(global.RedisSessionAdmin)
	t.Cleanup(func() {
		if prevErr == nil {
			_ = global.Redis().Register(global.RedisSessionAdmin, prevAdmin)
		}
	})

	// 禁用请求带超管操作者身份（缺身份的禁用被防线拒绝，与本用例无关）
	ctx := sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 1, Account: "boss"})
	account := "kick-noredis-1"
	removeUserByAccount(t, account)
	t.Cleanup(func() { removeUserByAccount(t, account) })

	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: account, Password: "123456", Nickname: "无 Redis 降级",
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err)

	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: account, Nickname: "无 Redis 降级", State: 0,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.NoError(t, err, "Redis 未装配时禁用修改应成功返回（静默降级）")
	require.NotNil(t, got)
	assert.Equal(t, int8(0), got.State, "禁用修改应正常落库")
}

// SECTION: 软删端点防线（保留账号 / 超管目标 / 自操作 / 操作者身份）与超管判定原语

// seedDeleteUser 建一个测试用户（角色随建）并按账号登记用后清理，返回主键。
func seedDeleteUser(t *testing.T, account string, genres ...int8) uint {
	t.Helper()
	removeUserByAccount(t, account)
	t.Cleanup(func() { removeUserByAccount(t, account) })

	pwdHash, err := userutil.Sum("delete-pass-123")
	require.NoError(t, err)
	record := &model.User{
		Account:      account,
		Nickname:     "软删测试",
		Password:     pwdHash,
		State:        1,
		CheckedGenre: uint8(genres[len(genres)-1]),
	}
	require.NoError(t, dao.NewUser().Create(context.Background(), genres, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))
	return record.ID
}

// userExists 用户在默认 scope 下可读（未被软删）。
func userExists(t *testing.T, id uint) bool {
	t.Helper()
	_, err := dao.NewVWUser().First(context.Background(), id)
	return err == nil
}

// deleteReservedID1Rows 硬删固定主键 1 的用户及其角色、统计行（三表 Unscoped）。
func deleteReservedID1Rows(db *gorm.DB) error {
	for _, step := range []struct {
		table any
		where string
	}{
		{&model.UserRole{}, "user_id = ?"},
		{&model.UserStat{}, "user_id = ?"},
		{&model.User{}, "id = ?"},
	} {
		if err := db.Unscoped().Where(step.where, 1).Delete(step.table).Error; err != nil {
			return err
		}
	}
	return nil
}

// seedReservedID1User 确保固定主键 1 的用户存在（保留账号：恒超管，与角色行
// 无关）：先硬删三表中 id=1 的残留，再以显式主键建一个仅持普通用户角色行的
// 用户——不带 super 角色行，证明保留账号的超管判定不依赖角色行。须先于用例
// 内其它自增用户落位（空库首个自增主键也是 1，后插会撞）；PostgreSQL 下显式
// 主键写入不推进自增序列，对齐后后续不带主键的插入不撞主键。用后硬删并撤销
// 其踢下线封禁标记。
func seedReservedID1User(t *testing.T, account string) {
	t.Helper()
	db, _ := global.Database().Get("platform")
	require.NoError(t, deleteReservedID1Rows(db))
	t.Cleanup(func() {
		assert.NoError(t, deleteReservedID1Rows(db))
		helper.UnblockAdminUser(context.Background(), 1)
	})

	require.NoError(t, db.Create(&model.User{
		ID: 1, Account: account, Nickname: "保留账号", Password: "x", State: 1,
		CheckedGenre: uint8(attr.RoleUser),
	}).Error)
	require.NoError(t, db.Create(&model.UserRole{UserID: 1, Genre: uint8(attr.RoleUser)}).Error)
	require.NoError(t, database.AlignSequence(db, &model.User{}))
}

// TestDeleteGuards 软删防线的裁决序：保留账号与超管目标（11017）先于自操作
// （11016）；无操作者身份拒绝（ErrorBadRequest）；正常删除软删目标并打管理端
// 封禁标记（即时踢下线）；主键为空与目标不存在分别落 ErrorBadRequest 与
// ErrorRequestData。
func TestDeleteGuards(t *testing.T) {
	setupDB(t) // 自带 miniredis 顶替管理端会话客户端（封禁标记存取隔离在进程内）

	ctx := context.Background()
	svc := new(Service)
	asActor := func(userID uint) context.Context {
		return sharedaudit.WithActor(ctx, sharedaudit.Actor{UserID: userID, Account: "actor"})
	}

	// 保留账号先落位（显式主键 1 的写入须先于本用例其它自增用户）
	seedReservedID1User(t, "del-reserved-1")

	// 用例 A 自删：操作者删自己（普通用户目标——超管目标先落 11017）→ 11016，
	// 目标未删
	selfID := seedDeleteUser(t, "del-self@t.com", int8(attr.RoleUser))
	err := svc.Delete(asActor(selfID), selfID)
	assert.True(t, xerror.IsXCode(err, moecode.UserSelfOperationDenied), "自删应拒绝 11016，实际: %v", err)
	assert.True(t, userExists(t, selfID), "自删被拒后目标不得被删")

	// 用例 B 删超管：目标持 super 角色行，操作者为另一超管 → 11017
	actorID := seedDeleteUser(t, "del-actor-super@t.com", int8(attr.RoleSuper))
	superID := seedDeleteUser(t, "del-target-super@t.com", int8(attr.RoleUser), int8(attr.RoleSuper))
	err = svc.Delete(asActor(actorID), superID)
	assert.True(t, xerror.IsXCode(err, moecode.UserDeleteSuperDenied), "删超管应拒绝 11017，实际: %v", err)
	assert.True(t, userExists(t, superID), "超管被拒后不得被删")

	// 用例 C 保留账号：固定主键 1 恒超管（仅持普通用户角色行）→ 11017；
	// 保留账号自删同样落在超管保护（11017 先于 11016）
	err = svc.Delete(asActor(actorID), 1)
	assert.True(t, xerror.IsXCode(err, moecode.UserDeleteSuperDenied), "保留账号应拒绝 11017，实际: %v", err)
	err = svc.Delete(asActor(1), 1)
	assert.True(t, xerror.IsXCode(err, moecode.UserDeleteSuperDenied), "保留账号自删应落在超管保护 11017，实际: %v", err)
	assert.True(t, userExists(t, 1), "保留账号不得被删")

	// 用例 D 无 Actor：ErrorBadRequest，目标未删
	noActorID := seedDeleteUser(t, "del-no-actor@t.com", int8(attr.RoleUser))
	err = svc.Delete(ctx, noActorID)
	assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "无操作者身份应拒绝 ErrorBadRequest，实际: %v", err)
	assert.True(t, userExists(t, noActorID), "缺操作者身份被拒后目标不得被删")

	// 入参防线：主键为空 → ErrorBadRequest；目标不存在 → ErrorRequestData
	err = svc.Delete(asActor(actorID), 0)
	assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "主键为空应拒绝，实际: %v", err)
	err = svc.Delete(asActor(actorID), 999999999)
	assert.True(t, xerror.IsXCode(err, ecode.ErrorRequestData), "目标不存在应落 ErrorRequestData，实际: %v", err)

	// 用例 E 正常：超管操作者删普通用户 → 成功、软删、打封禁标记
	normalID := seedDeleteUser(t, "del-normal@t.com", int8(attr.RoleUser))
	assert.False(t, helper.IsAdminUserBlocked(ctx, normalID), "前置：新用户不应有封禁标记")
	require.NoError(t, svc.Delete(asActor(actorID), normalID))
	assert.False(t, userExists(t, normalID), "目标应已软删")
	assert.True(t, helper.IsAdminUserBlocked(ctx, normalID), "软删应打管理端封禁标记（即时踢下线）")
}

// TestDeleteWithoutActorDenied 单独钉住：无操作者身份的 Delete 恒拒绝
// （ErrorBadRequest），目标未被软删、也未打封禁标记——缺身份不得退化成
// 「任何调用方都能删」。
func TestDeleteWithoutActorDenied(t *testing.T) {
	setupDB(t)

	ctx := context.Background()
	id := seedDeleteUser(t, "del-no-actor-pinned@t.com", int8(attr.RoleUser))

	err := new(Service).Delete(ctx, id)
	require.Error(t, err)
	assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "无操作者身份应拒绝 ErrorBadRequest，实际: %v", err)
	assert.True(t, userExists(t, id), "被拒的删除不得软删目标")
	assert.False(t, helper.IsAdminUserBlocked(ctx, id), "被拒的删除不得打封禁标记")
}

// TestSuperPrimitivesFailDirections 超管判定原语（两侧失败方向相反，均为有意
// 的安全取舍）：目标侧 isSuperUser——固定主键 1 恒真；钩子注入以钩子为准
// （角色行不再参与）；钩子出错按真（宁可不删）；未注入按角色行。操作者侧
// isSuperActor——固定主键 1 恒真；钩子注入以钩子为准；钩子出错按假（宁可不
// 放行）；未注入按库内角色行，读失败按假。
func TestSuperPrimitivesFailDirections(t *testing.T) {
	setupDB(t)

	ctx := context.Background()
	t.Cleanup(registry.ResetForTest)

	superGenre := uint8(attr.RoleSuper)
	plain := &model.VWUser{}
	super := &model.VWUser{User: model.User{UserRoles: []*model.UserRole{{Genre: superGenre}}}}

	// 未注入：按角色行；固定主键 1 恒真
	assert.True(t, isSuperUser(ctx, 7, super), "持 super 角色行即超管")
	assert.False(t, isSuperUser(ctx, 7, plain), "无角色行不是超管")
	assert.True(t, isSuperUser(ctx, 1, plain), "固定主键 1 恒超管（不看角色行）")

	// 注入：以钩子为准
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(context.Context, uint) (bool, error) {
		return false, nil
	}})
	assert.False(t, isSuperUser(ctx, 7, super), "钩子注入后以钩子为准（角色行不参与）")
	assert.True(t, isSuperUser(ctx, 1, plain), "固定主键 1 恒超管（钩子不参与）")

	// 注入出错：目标侧按真
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(context.Context, uint) (bool, error) {
		return false, errors.New("boom")
	}})
	assert.True(t, isSuperUser(ctx, 7, plain), "钩子出错目标侧按超管处理（宁可不删）")

	// SECTION: 操作者侧

	registry.ResetForTest()

	// 未注入：按库内角色行；读失败按假；固定主键 1 恒真
	actorSuper := seedDeleteUser(t, "del-prim-actor-super@t.com", int8(attr.RoleSuper))
	actorPlain := seedDeleteUser(t, "del-prim-actor-plain@t.com", int8(attr.RoleUser))
	assert.True(t, isSuperActor(ctx, sharedaudit.Actor{UserID: actorSuper}), "持 super 角色行的操作者是超管")
	assert.False(t, isSuperActor(ctx, sharedaudit.Actor{UserID: actorPlain}), "普通用户操作者不是超管")
	assert.False(t, isSuperActor(ctx, sharedaudit.Actor{UserID: 999999999}), "用户不存在读失败按非超管")
	assert.True(t, isSuperActor(ctx, sharedaudit.Actor{UserID: 1}), "固定主键 1 恒超管")

	// 注入：以钩子为准
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(_ context.Context, userID uint) (bool, error) {
		return userID == actorPlain, nil
	}})
	assert.False(t, isSuperActor(ctx, sharedaudit.Actor{UserID: actorSuper}), "钩子注入后以钩子为准（角色行不参与）")
	assert.True(t, isSuperActor(ctx, sharedaudit.Actor{UserID: actorPlain}), "钩子注入后以钩子为准")
	assert.True(t, isSuperActor(ctx, sharedaudit.Actor{UserID: 1}), "固定主键 1 恒超管（钩子不参与）")

	// 注入出错：操作者侧按假
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(context.Context, uint) (bool, error) {
		return true, errors.New("boom")
	}})
	assert.False(t, isSuperActor(ctx, sharedaudit.Actor{UserID: actorSuper}), "钩子出错操作者侧按非超管处理（宁可不放行）")
	assert.True(t, isSuperActor(ctx, sharedaudit.Actor{UserID: 1}), "固定主键 1 恒超管（钩子出错不影响）")
}

// SECTION: 修改用户防线（自禁用 / 保留账号 / 超管保护）与账号名占位（含软删行）

// userState 读用户当前状态（默认 scope）：被拒的修改不得改动状态。
func userState(t *testing.T, id uint) int8 {
	t.Helper()
	record, err := dao.NewVWUser().First(context.Background(), id)
	require.NoError(t, err)
	return record.State
}

// TestModifyGuards 修改用户防线的裁决序：自禁用（11016）先于保留账号（11017：
// 不可禁用、不可去 super）先于超管保护（11019）。非超管操作者改超管目标（仅
// 改昵称、降权均拒）、授 super（含自我提权与建号）一律 11019，缺操作者身份
// 的禁用一律拒绝（fail-secure）；超管操作者放行——禁用超管目标成功且即时踢
// 下线，固定主键 1 的操作者（仅持普通角色行）可授 super；不涉 super 的建号
// 不受防线影响。
func TestModifyGuards(t *testing.T) {
	setupDB(t) // 自带 miniredis 顶替管理端会话客户端（封禁标记存取隔离在进程内）

	ctx := context.Background()
	svc := new(Service)
	asActor := func(userID uint) context.Context {
		return sharedaudit.WithActor(ctx, sharedaudit.Actor{UserID: userID, Account: "actor"})
	}
	userGenre, superGenre := int8(attr.RoleUser), int8(attr.RoleSuper)
	modify := func(c context.Context, id uint, account string, state int8, genres ...int8) (*Entity, error) {
		return svc.Modify(c, id, &ModifyRequest{Account: account, Nickname: "防线测试", State: state, Genres: genres})
	}

	// 保留账号先落位（显式主键 1 的写入须先于本用例其它自增用户）
	seedReservedID1User(t, "mod-reserved-1")
	superActorID := seedDeleteUser(t, "mod-actor-super@t.com", int8(attr.RoleSuper))
	plainActorID := seedDeleteUser(t, "mod-actor-plain@t.com", int8(attr.RoleUser))

	// 用例 A 自禁用：操作者禁用自己 → 11016，状态未改
	selfID := seedDeleteUser(t, "mod-self@t.com", int8(attr.RoleUser))
	_, err := modify(asActor(selfID), selfID, "mod-self@t.com", 0, userGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserSelfOperationDenied), "自禁用应拒绝 11016，实际: %v", err)
	assert.Equal(t, int8(1), userState(t, selfID), "自禁用被拒后状态不得改动")

	// 用例 B 保留账号不可禁用：超管操作者禁用固定主键 1 → 11017；保留账号自禁用
	// 落在自操作（11016 先于 11017）
	_, err = modify(asActor(superActorID), 1, "mod-reserved-1", 0, userGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserDeleteSuperDenied), "禁用保留账号应拒绝 11017，实际: %v", err)
	_, err = modify(asActor(1), 1, "mod-reserved-1", 0, userGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserSelfOperationDenied), "保留账号自禁用应落在自操作 11016，实际: %v", err)
	assert.Equal(t, int8(1), userState(t, 1), "保留账号状态不得改动")

	// 用例 B2 保留账号不可去 super：超管操作者把固定主键 1 的角色集改为不含
	// super → 11017，角色行未被改动（保留账号恒持 super，超管基数 ≥1 的锚点）
	_, err = modify(asActor(superActorID), 1, "mod-reserved-1", 1, userGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserDeleteSuperDenied), "保留账号角色集去除 super 应拒绝 11017，实际: %v", err)
	storedID1, err := dao.NewVWUser().First(ctx, 1, "UserRoles")
	require.NoError(t, err)
	assert.Equal(t, []int8{int8(attr.RoleUser)}, storedID1.Genres(), "被拒的修改不得改动保留账号角色行")

	// 用例 C 非超管改超管：目标持 super 角色行，普通操作者仅改昵称（角色不变）
	// 也拒、降权也拒、缺操作者身份同样拒 → 11019，目标未被改动
	superID := seedDeleteUser(t, "mod-target-super@t.com", int8(attr.RoleUser), int8(attr.RoleSuper))
	_, err = modify(asActor(plainActorID), superID, "mod-target-super@t.com", 1, userGenre, superGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "非超管改超管（仅改昵称）应拒绝 11019，实际: %v", err)
	_, err = modify(asActor(plainActorID), superID, "mod-target-super@t.com", 1, userGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "非超管给超管降权应拒绝 11019，实际: %v", err)
	_, err = modify(ctx, superID, "mod-target-super@t.com", 1, userGenre, superGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "缺操作者身份改超管应拒绝 11019，实际: %v", err)
	stored, err := dao.NewVWUser().First(ctx, superID, "UserRoles")
	require.NoError(t, err)
	assert.Equal(t, "软删测试", stored.Nickname, "被拒的修改不得改动昵称")
	assert.True(t, stored.HasRole(uint8(superGenre)), "被拒的降权不得移除 super 角色行")

	// 用例 D 非超管授 super：普通操作者给普通目标加 super → 11019；自我提权同样
	// 拒；建号带 super 同样 11019（缺操作者身份亦拒）；不涉 super 的建号放行
	plainID := seedDeleteUser(t, "mod-target-plain@t.com", int8(attr.RoleUser))
	_, err = modify(asActor(plainActorID), plainID, "mod-target-plain@t.com", 1, userGenre, superGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "非超管授 super 应拒绝 11019，实际: %v", err)
	_, err = modify(asActor(plainActorID), plainActorID, "mod-actor-plain@t.com", 1, userGenre, superGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "自我提权应拒绝 11019，实际: %v", err)
	_, err = svc.Create(asActor(plainActorID), &CreateRequest{
		Account: "mod-create-super@t.com", Password: "123456", Nickname: "建超管", Genres: []int8{superGenre},
	})
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "非超管建超管应拒绝 11019，实际: %v", err)
	_, err = svc.Create(ctx, &CreateRequest{
		Account: "mod-create-super@t.com", Password: "123456", Nickname: "建超管", Genres: []int8{superGenre},
	})
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "缺操作者身份建超管应拒绝 11019，实际: %v", err)
	exists, err := dao.NewUser().AccountExistsUnscoped(ctx, "mod-create-super@t.com")
	require.NoError(t, err)
	assert.False(t, exists, "被拒的建号不得落库")
	removeUserByAccount(t, "mod-create-plain@t.com")
	t.Cleanup(func() { removeUserByAccount(t, "mod-create-plain@t.com") })
	_, err = svc.Create(asActor(plainActorID), &CreateRequest{
		Account: "mod-create-plain@t.com", Password: "123456", Nickname: "建普通", Genres: []int8{userGenre},
	})
	require.NoError(t, err, "非超管建普通用户应放行")
	stored, err = dao.NewVWUser().First(ctx, plainID, "UserRoles")
	require.NoError(t, err)
	assert.False(t, stored.HasRole(uint8(superGenre)), "被拒的授权不得落入 super 角色行")

	// 用例 E 超管放行：超管操作者禁用超管目标 → 成功且即时踢下线；固定主键 1 的
	// 操作者（仅持普通角色行）授 super → 成功
	got, err := modify(asActor(superActorID), superID, "mod-target-super@t.com", 0, userGenre, superGenre)
	require.NoError(t, err, "超管操作者禁用超管目标应放行，实际: %v", err)
	assert.Equal(t, int8(0), got.State, "禁用应落库")
	assert.True(t, helper.IsAdminUserBlocked(ctx, superID), "禁用超管目标应打管理端封禁标记（即时踢下线）")
	got, err = modify(asActor(1), plainID, "mod-target-plain@t.com", 1, userGenre, superGenre)
	require.NoError(t, err, "保留账号操作者授 super 应放行，实际: %v", err)
	assert.Equal(t, []int8{int8(attr.RoleUser), int8(attr.RoleSuper)}, got.Genres, "授权应落入角色集")
}

// TestModifyDisableWithoutActorDenied 单独钉住：无操作者身份的禁用恒拒绝
// （11016，fail-secure——缺身份无法判定是否自禁用，一律不放行），目标状态
// 未被改动、也未打封禁标记。
func TestModifyDisableWithoutActorDenied(t *testing.T) {
	setupDB(t)

	ctx := context.Background()
	id := seedDeleteUser(t, "mod-no-actor-disable@t.com", int8(attr.RoleUser))

	_, err := new(Service).Modify(ctx, id, &ModifyRequest{
		Account: "mod-no-actor-disable@t.com", Nickname: "软删测试", State: 0,
		Genres: []int8{int8(attr.RoleUser)},
	})
	require.Error(t, err)
	assert.True(t, xerror.IsXCode(err, moecode.UserSelfOperationDenied), "无操作者身份的禁用应拒绝 11016，实际: %v", err)
	assert.Equal(t, int8(1), userState(t, id), "被拒的禁用不得改动状态")
	assert.False(t, helper.IsAdminUserBlocked(ctx, id), "被拒的禁用不得打封禁标记")
}

// TestAccountArchivedOnRename 账号名占位跨软删行：users.account 唯一索引不因
// 软删释放，改名或建号撞上已软删账号按「账号名已被使用（含已删除账号）」
// 拒绝（11018）；撞未软删账号仍走既有的「数据已存在」；账号不变的修改不判
// 占用；改为未占用的名字成功。
func TestAccountArchivedOnRename(t *testing.T) {
	setupDB(t)

	ctx := context.Background()
	svc := new(Service)
	superCtx := sharedaudit.WithActor(ctx, sharedaudit.Actor{UserID: 1, Account: "super"})
	userGenre := int8(attr.RoleUser)

	liveID := seedDeleteUser(t, "archived-live-a", int8(attr.RoleUser))
	archivedID := seedDeleteUser(t, "archived_x", int8(attr.RoleUser))
	require.NoError(t, dao.NewUser().SoftDelete(ctx, archivedID))
	seedDeleteUser(t, "archived-live-c", int8(attr.RoleUser))
	removeUserByAccount(t, "archived-renamed-a")
	t.Cleanup(func() { removeUserByAccount(t, "archived-renamed-a") })

	// 改名撞已软删账号 → 11018，账号未改
	_, err := svc.Modify(superCtx, liveID, &ModifyRequest{
		Account: "archived_x", Nickname: "软删测试", State: 1, Genres: []int8{userGenre},
	})
	assert.True(t, xerror.IsXCode(err, moecode.UserAccountArchived), "改名撞已软删账号应拒绝 11018，实际: %v", err)
	stored, err := dao.NewVWUser().First(ctx, liveID)
	require.NoError(t, err)
	assert.Equal(t, "archived-live-a", stored.Account, "被拒的改名不得改动账号")

	// 建号撞已软删账号 → 11018
	_, err = svc.Create(superCtx, &CreateRequest{
		Account: "archived_x", Password: "123456", Nickname: "n", Genres: []int8{userGenre},
	})
	assert.True(t, xerror.IsXCode(err, moecode.UserAccountArchived), "建号撞已软删账号应拒绝 11018，实际: %v", err)

	// 撞未软删账号：改名与建号仍走既有的「数据已存在」
	_, err = svc.Modify(superCtx, liveID, &ModifyRequest{
		Account: "archived-live-c", Nickname: "软删测试", State: 1, Genres: []int8{userGenre},
	})
	assert.True(t, xerror.IsXCode(err, ecode.ErrorRecordExist), "改名撞未软删账号应拒绝 ErrorRecordExist，实际: %v", err)
	_, err = svc.Create(superCtx, &CreateRequest{
		Account: "archived-live-c", Password: "123456", Nickname: "n", Genres: []int8{userGenre},
	})
	assert.True(t, xerror.IsXCode(err, ecode.ErrorRecordExist), "建号撞未软删账号应拒绝 ErrorRecordExist，实际: %v", err)

	// 账号不变的修改不判占用
	_, err = svc.Modify(superCtx, liveID, &ModifyRequest{
		Account: "archived-live-a", Nickname: "只改昵称", State: 1, Genres: []int8{userGenre},
	})
	require.NoError(t, err, "账号不变不得判占用")

	// 改为未占用的名字 → 成功
	got, err := svc.Modify(superCtx, liveID, &ModifyRequest{
		Account: "archived-renamed-a", Nickname: "只改昵称", State: 1, Genres: []int8{userGenre},
	})
	require.NoError(t, err, "改为未占用的账号应成功")
	assert.Equal(t, "archived-renamed-a", got.Account)
}

// TestSuperCheckFailureDirections 超管判定钩子出错时修改防线的失败方向（两侧
// 相反、均为有意的安全取舍）：目标侧按超管论——钩子出错时普通操作者改普通
// 目标（仅改昵称）也被 11019 拦；操作者侧按非超管论——实际持 super 角色行的
// 操作者在钩子出错时改超管目标、授 super 均被 11019 拦（目标侧由钩子正常
// 裁决，隔离出操作者侧）；固定主键 1 的操作者不经钩子，钩子全局出错下仍可操作。
func TestSuperCheckFailureDirections(t *testing.T) {
	setupDB(t)

	ctx := context.Background()
	svc := new(Service)
	t.Cleanup(registry.ResetForTest)
	asActor := func(userID uint) context.Context {
		return sharedaudit.WithActor(ctx, sharedaudit.Actor{UserID: userID, Account: "actor"})
	}
	userGenre, superGenre := int8(attr.RoleUser), int8(attr.RoleSuper)
	plainActorID := seedDeleteUser(t, "hook-actor-plain@t.com", int8(attr.RoleUser))
	superActorID := seedDeleteUser(t, "hook-actor-super@t.com", int8(attr.RoleSuper))
	targetID := seedDeleteUser(t, "hook-target@t.com", int8(attr.RoleUser))
	modify := func(actorID uint, genres ...int8) error {
		_, err := svc.Modify(asActor(actorID), targetID, &ModifyRequest{
			Account: "hook-target@t.com", Nickname: "钩子方向", State: 1, Genres: genres,
		})
		return err
	}
	boom := errors.New("boom")

	// 基线（未登记钩子）：普通操作者改普通目标、超管操作者改超管目标与授 super
	// 均放行；每步后把目标角色复位，避免状态串到下一步
	require.NoError(t, modify(plainActorID, userGenre), "基线：普通操作者改普通目标应放行")
	require.NoError(t, modify(superActorID, userGenre, superGenre), "基线：超管操作者授 super 应放行")
	require.NoError(t, modify(superActorID, userGenre), "基线：超管操作者给超管目标降权应放行")

	// 目标侧：钩子出错按超管论——普通操作者仅改昵称也被拦
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(context.Context, uint) (bool, error) {
		return false, boom
	}})
	err := modify(plainActorID, userGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "钩子出错目标侧按超管论，应拒绝 11019，实际: %v", err)

	// 操作者侧（改超管目标）：钩子对目标正常判超管、仅对操作者出错——实际持
	// super 的操作者仅改昵称也被拦
	registry.ResetForTest()
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(_ context.Context, id uint) (bool, error) {
		if id == superActorID {
			return true, boom
		}
		return id == targetID, nil
	}})
	err = modify(superActorID, userGenre, superGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "钩子出错操作者侧按非超管论：改超管目标应拒绝 11019，实际: %v", err)

	// 操作者侧（授 super）：钩子对目标判普通、仅对操作者出错——实际持 super 的
	// 操作者授 super 被拦
	registry.ResetForTest()
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(_ context.Context, id uint) (bool, error) {
		if id == superActorID {
			return true, boom
		}
		return false, nil
	}})
	err = modify(superActorID, userGenre, superGenre)
	assert.True(t, xerror.IsXCode(err, moecode.UserModifySuperDenied), "钩子出错操作者侧按非超管论：授 super 应拒绝 11019，实际: %v", err)

	// 固定主键 1 的操作者不经钩子：钩子全局出错下仍可授 super
	registry.ResetForTest()
	registry.RegisterAdminRoleHook(registry.AdminRoleHook{IsSuper: func(context.Context, uint) (bool, error) {
		return false, boom
	}})
	require.NoError(t, modify(1, userGenre, superGenre), "固定主键 1 的操作者不经钩子，钩子出错仍应放行")
}

// TestWrapUpdateErr 改用户落库错误出口：撞唯一约束折叠为账号占用码——占用预检
// 通过后、落库前账号被并发请求占住，预检拦不住、由唯一索引兜底；其余落库错误
// 按保存失败包装。撞键取自当前方言的真实落库（临时表两次插入同一唯一值），
// 经 DAO 同款 xerror 包装后仍须识别——framework/dberror 按驱动错误类型判定，
// 不依赖消息文本。
func TestWrapUpdateErr(t *testing.T) {
	setupDB(t)

	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)

	const table = "wrap_update_err_probe"
	require.NoError(t, db.Exec("DROP TABLE IF EXISTS "+table).Error)
	require.NoError(t, db.Exec("CREATE TABLE "+table+" (name VARCHAR(63) NOT NULL UNIQUE)").Error)
	t.Cleanup(func() { _ = db.Exec("DROP TABLE IF EXISTS " + table).Error })

	// 真实撞键：同值二次插入触发当前方言的唯一约束冲突
	require.NoError(t, db.Exec("INSERT INTO "+table+" (name) VALUES (?)", "dup").Error)
	dup := db.Exec("INSERT INTO "+table+" (name) VALUES (?)", "dup")
	require.Error(t, dup.Error, "二次插入同唯一值应触发唯一约束冲突")

	err = wrapUpdateErr(xerror.WrapWithXCode(dup.Error, xcode.DBFailed))
	assert.True(t, xerror.IsXCode(err, moecode.UserAccountArchived), "撞唯一约束应折叠为 11018，实际: %v", err)

	err = wrapUpdateErr(xerror.WrapWithXCode(errors.New("connection refused"), xcode.DBFailed))
	assert.True(t, xerror.IsXCode(err, ecode.ErrorSavedData), "其余落库错误应按保存失败包装，实际: %v", err)
}
