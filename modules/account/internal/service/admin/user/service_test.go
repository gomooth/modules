package user

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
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
// 不受影响。
func setupDB(t *testing.T) {
	t.Helper()
	if err := testhelper.SetupTestWithDB(); err != nil {
		t.Skipf("skip user service tests: setup failed: %v", err)
	}
	dao.SetupAccountTablesForTest()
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

// —— 角色零值放行（管理端可表达纯 user 角色账号）——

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
		Genres:   []uint8{uint8(attr.RoleUser)},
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

	_, err = svc.Modify(ctx, id2, &ModifyRequest{
		Account:  account + "2",
		Nickname: "双角色测试",
		State:    1,
		Genres:   []uint8{uint8(attr.RoleUser)},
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

	pure := &ModifyRequest{Account: "acc", Nickname: "n", State: 1, Genres: []uint8{0}}
	assert.NoError(t, pure.Validate(), "纯 RoleUser（genre 0）应放行")
}

// TestAdminPasswordMinLength 管理端建/改用户密码长度下限（对齐用户侧
// ≥6：同密码资产两端校验口径一致，admin 通道不再可落 1 位密码）。
func TestAdminPasswordMinLength(t *testing.T) {
	create := &CreateRequest{Account: "acc", Nickname: "n", Password: "123", Genres: []uint8{0}}
	assert.Error(t, create.Validate(), "建用户短密码应被拒绝")

	modify := &ModifyRequest{Account: "acc", Nickname: "n", State: 1, Genres: []uint8{0}, Password: "123"}
	assert.Error(t, modify.Validate(), "改用户短密码应被拒绝（密码非空时同口径）")

	modifySkip := &ModifyRequest{Account: "acc", Nickname: "n", State: 1, Genres: []uint8{0}}
	assert.NoError(t, modifySkip.Validate(), "改用户不带密码（不修改）应放行")

	ok := &CreateRequest{Account: "acc", Nickname: "n", Password: "123456", Genres: []uint8{0}}
	assert.NoError(t, ok.Validate(), "六位密码应放行")
}

// —— 建用户 / 改用户响应与库内角色一致 ——

// removeUserByAccount 按账号硬删测试用户及其角色、统计行（清理失败即用例失败）。
func removeUserByAccount(t *testing.T, account string) {
	t.Helper()
	require.NoError(t, dao.RemoveUserByAccountForTest(account))
}

// 创建响应的角色等于库内角色（含隐含的普通用户角色）。
func TestCreateResponseReflectsStoredGenres(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "resp-create-1")
	t.Cleanup(func() { removeUserByAccount(t, "resp-create-1") })

	got, err := new(Service).Create(context.Background(), &CreateRequest{
		Account: "resp-create-1", Password: "123456", Nickname: "n", Genres: []uint8{uint8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.Equal(t, []int8{int8(attr.RoleUser), int8(attr.RoleSuper)}, got.Genres)
}

// 修改响应的角色等于修改后的库内角色。
func TestModifyResponseReflectsStoredGenres(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "resp-modify-1")
	t.Cleanup(func() { removeUserByAccount(t, "resp-modify-1") })

	ctx := context.Background()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "resp-modify-1", Password: "123456", Nickname: "n", Genres: []uint8{uint8(attr.RoleSuper)},
	})
	require.NoError(t, err)

	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "resp-modify-1", Nickname: "n", State: 1, Genres: []uint8{uint8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, []int8{int8(attr.RoleUser)}, got.Genres)
}

// 重复角色值不撞唯一索引。
func TestModifyAcceptsDuplicateGenres(t *testing.T) {
	setupDB(t)
	removeUserByAccount(t, "resp-dup-1")
	t.Cleanup(func() { removeUserByAccount(t, "resp-dup-1") })

	ctx := context.Background()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "resp-dup-1", Password: "123456", Nickname: "n", Genres: []uint8{uint8(attr.RoleSuper)},
	})
	require.NoError(t, err)

	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "resp-dup-1", Nickname: "n", State: 1,
		Genres: []uint8{uint8(attr.RoleSuper), uint8(attr.RoleSuper)},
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

	ctx := context.Background()
	svc := new(Service)
	created, err := svc.Create(ctx, &CreateRequest{
		Account: "checked-genre-1", Password: "123456", Nickname: "n",
		Genres: []uint8{uint8(attr.RoleUser), uint8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	require.Equal(t, uint8(attr.RoleSuper), created.CheckedGenre) // 建用户取最大值

	got, err := svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "checked-genre-1", Nickname: "n", State: 1,
		Genres: []uint8{uint8(attr.RoleUser), uint8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(attr.RoleSuper), got.CheckedGenre, "现值仍在新角色集内应保持") // Modify Genres=[0,1]

	got, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "checked-genre-1", Nickname: "n", State: 1,
		Genres: []uint8{uint8(attr.RoleUser)},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(attr.RoleUser), got.CheckedGenre, "现值不在新角色集内应取新角色集最大值") // Modify Genres=[0]

	stored, err := dao.NewVWUser().First(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, attr.RoleUser, stored.CurrentRole(), "降级后当前选择角色不应仍是超管")

	got, err = svc.Modify(ctx, created.ID, &ModifyRequest{
		Account: "checked-genre-1", Nickname: "n", State: 1,
		Genres: []uint8{uint8(attr.RoleUser), uint8(attr.RoleSuper)},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(attr.RoleUser), got.CheckedGenre, "现值（普通用户）仍在新角色集内应保持，不被抬为超管") // 再 Modify Genres=[0,1]
}
