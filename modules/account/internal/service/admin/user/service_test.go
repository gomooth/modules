package user

import (
	"context"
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
	if err := testhelper.SetupTestWithDB(); err != nil {
		t.Skipf("skip user service tests: setup failed: %v", err)
	}
	dao.SetupAccountTablesForTest()

	ctx := context.Background()
	db, _ := global.Database().Get("platform")
	account := "roleuser-crud-test@t.com"
	cleanup := func() {
		for _, acc := range []string{account, account + "2"} {
			var ids []uint
			db.Unscoped().Model(&model.User{}).Where("account = ?", acc).Pluck("id", &ids)
			if len(ids) > 0 {
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
				db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
				db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
			}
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
// （防「全删+空插」清空角色）；纯 RoleUser（genre 0）合法放行。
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
