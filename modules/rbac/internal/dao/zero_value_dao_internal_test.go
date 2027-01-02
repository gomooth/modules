package dao

import (
	"context"
	"strings"
	"testing"

	"github.com/gomooth/framework/dbquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// TestZeroValueDAOReturnsUnavailable 零值 DAO 守卫语义：连接不可达时工厂返回
// 零值 DAO（db/dao/searcher 全 nil），各导出方法首行按所用字段守卫、报带模块名
// 的「连接不可达」错误，而非 nil deref panic。连接不可达经 Unregister 模拟，
// 用例尾恢复注册——包内其余用例与 -count=2 复跑依赖原连接。
// （工厂路径即真实生产路径：连接未注册/未就绪时 New* 同样落在零值形态。）
// 断言按 DAO 名前缀收紧：守卫文本拼错名与漏守卫同样红。
func TestZeroValueDAOReturnsUnavailable(t *testing.T) {
	name := DBName()
	db, err := global.Database().Get(name)
	require.NoError(t, err, "TestMain 已装配连接，取用不应失败")
	require.NoError(t, global.Database().Unregister(name))
	t.Cleanup(func() { _ = global.Database().Register(name, db) })

	ctx := context.Background()
	want := func(who string) func(t *testing.T, err error) {
		prefix := "rbac dao." + who + ": database connection"
		return func(t *testing.T, err error) {
			require.Error(t, err, "零值 DAO 应报错而非 panic")
			assert.True(t, strings.HasPrefix(err.Error(), prefix), "错误应以 %q 开头，实际: %s", prefix, err.Error())
		}
	}

	t.Run("department", func(t *testing.T) {
		d := NewDepartment()
		bad := want("department")
		var err error
		_, err = d.First(ctx, 1)
		bad(t, err)
		err = d.Create(ctx, &model.Department{})
		bad(t, err)
		err = d.Save(ctx, &model.Department{})
		bad(t, err)
		_, err = d.Delete(ctx, 1)
		bad(t, err)
		_, _, err = d.Paginate(ctx, dbquery.NewQuery(filter.Department{}))
		bad(t, err)
		_, err = d.All(ctx)
		bad(t, err)
		_, err = d.HasChildren(ctx, 1)
		bad(t, err)
	})

	t.Run("menu", func(t *testing.T) {
		m := NewMenu()
		bad := want("menu")
		var err error
		_, err = m.First(ctx, 1)
		bad(t, err)
		err = m.Create(ctx, &model.Menu{})
		bad(t, err)
		err = m.Save(ctx, &model.Menu{})
		bad(t, err)
		_, err = m.Delete(ctx, 1)
		bad(t, err)
		_, _, err = m.Paginate(ctx, dbquery.NewQuery(filter.Menu{}))
		bad(t, err)
		_, err = m.MenusOfUser(ctx, 1)
		bad(t, err)
		_, err = m.All(ctx)
		bad(t, err)
		_, err = m.AllIncludeDisabled(ctx)
		bad(t, err)
		_, err = m.CountByPermissionID(ctx, 1)
		bad(t, err)
		_, err = m.CountChildren(ctx, 1)
		bad(t, err)
		_, err = m.ListByIDs(ctx, []uint{1})
		bad(t, err)
		_, err = m.CreateBaseline(ctx, nil, nil)
		bad(t, err)
		_, err = m.BackfillMissing(ctx, nil, nil)
		bad(t, err)
	})

	t.Run("permission", func(t *testing.T) {
		p := NewPermission()
		bad := want("permission")
		var err error
		_, err = p.First(ctx, 1)
		bad(t, err)
		_, err = p.FirstByAPIPoint(ctx, "GET", "/x")
		bad(t, err)
		err = p.Create(ctx, &model.Permission{})
		bad(t, err)
		err = p.Update(ctx, 1, &model.Permission{})
		bad(t, err)
		_, err = p.Delete(ctx, 1)
		bad(t, err)
		_, _, err = p.Paginate(ctx, dbquery.NewQuery(filter.Permission{}))
		bad(t, err)
		_, err = p.PermissionsOfUser(ctx, 1)
		bad(t, err)
		_, err = p.UserIDsOfPermission(ctx, "GET", "/x")
		bad(t, err)
		_, err = p.ListByIDs(ctx, []uint{1})
		bad(t, err)
		_, err = p.ListUnresolvedAPIPoints(ctx)
		bad(t, err)
		_, err = p.ListAPIPoints(ctx)
		bad(t, err)
		_, _, err = p.RetireAPIPoints(ctx, []uint{1})
		bad(t, err)
		err = p.Modify(ctx, 1, "t", 1, nil)
		bad(t, err)
		_, err = p.UpdateMenuIDIfUnresolved(ctx, 1, 1)
		bad(t, err)
		_, err = p.UpdateMenuIDIfDangling(ctx, 1, 1)
		bad(t, err)
		_, _, err = p.ConvergeDuplicateAPIPoints(ctx)
		bad(t, err)
	})

	t.Run("role", func(t *testing.T) {
		r := NewRole()
		bad := want("role")
		var err error
		_, err = r.First(ctx, 1)
		bad(t, err)
		_, err = r.FirstByTitle(ctx, "t")
		bad(t, err)
		_, err = r.FirstByTitleUnscoped(ctx, "t")
		bad(t, err)
		err = r.Restore(ctx, 1)
		bad(t, err)
		err = r.Create(ctx, &model.Role{})
		bad(t, err)
		err = r.Save(ctx, &model.Role{})
		bad(t, err)
		_, err = r.Delete(ctx, 1)
		bad(t, err)
		err = r.Update(ctx, 1, &model.Role{})
		bad(t, err)
		_, _, err = r.Paginate(ctx, dbquery.NewQuery(filter.Role{}))
		bad(t, err)
		_, err = r.RolesOfUser(ctx, 1)
		bad(t, err)
		_, err = r.RolesOfUsers(ctx, []uint{1})
		bad(t, err)
		err = r.SetScope(ctx, 1, 0, []uint{1})
		bad(t, err)
		_, err = r.CreateRoleWithBindings(ctx, model.RoleSeed{}, nil, nil)
		bad(t, err)
		_, err = r.GrantPermissions(ctx, "t", nil, nil)
		bad(t, err)
		_, err = r.GrantMenus(ctx, "t", nil, nil)
		bad(t, err)
	})

	t.Run("roleAuthorization", func(t *testing.T) {
		ra := NewRoleAuthorization()
		bad := want("roleAuthorization")
		var err error
		_, err = ra.AuthorizationOfRole(ctx, 1)
		bad(t, err)
		err = ra.ReplaceAuthorizationGuarded(ctx, 1, 1, []uint{1}, []uint{1}, "super")
		bad(t, err)
		err = ra.PrecheckReplaceAuthorization(ctx, 1, 1, []uint{1}, []uint{1}, "super")
		bad(t, err)
	})

	t.Run("roleDepartment", func(t *testing.T) {
		rd := NewRoleDepartment()
		bad := want("roleDepartment")
		var err error
		err = rd.Creates(ctx, []*model.RoleDepartment{{}})
		bad(t, err)
		err = rd.DeleteByRole(ctx, 1)
		bad(t, err)
		_, err = rd.DepartmentIDsOfRole(ctx, 1)
		bad(t, err)
		_, err = rd.DepartmentIDsOfUser(ctx, 1)
		bad(t, err)
	})

	t.Run("roleMenu", func(t *testing.T) {
		rm := NewRoleMenu()
		bad := want("roleMenu")
		var err error
		err = rm.Creates(ctx, []*model.RoleMenu{{}})
		bad(t, err)
		err = rm.DeleteByRole(ctx, 1)
		bad(t, err)
	})

	t.Run("rolePermission", func(t *testing.T) {
		rp := NewRolePermission()
		bad := want("rolePermission")
		var err error
		err = rp.Creates(ctx, []*model.RolePermission{{}})
		bad(t, err)
		err = rp.DeleteByRole(ctx, 1)
		bad(t, err)
		_, err = rp.PermissionIDsOfRole(ctx, 1)
		bad(t, err)
	})

	t.Run("rbacUserRole", func(t *testing.T) {
		ur := NewRbacUserRole()
		bad := want("rbacUserRole")
		var err error
		err = ur.Creates(ctx, []*model.RbacUserRole{{}})
		bad(t, err)
		_, err = ur.BindFirstOrCreate(ctx, 1, 1)
		bad(t, err)
		err = ur.DeleteByUser(ctx, 1)
		bad(t, err)
		_, err = ur.UserIDsOfRole(ctx, 1)
		bad(t, err)
		err = ur.ReplaceUserRoles(ctx, 1, 1, []uint{1}, "super")
		bad(t, err)
		err = ur.PrecheckReplaceUserRoles(ctx, 1, 1, []uint{1}, "super")
		bad(t, err)
		_, err = ur.RoleIDsOfUser(ctx, 1)
		bad(t, err)
	})

	t.Run("rbacUserPermission", func(t *testing.T) {
		up := NewRbacUserPermission()
		bad := want("rbacUserPermission")
		var err error
		err = up.Creates(ctx, []*model.RbacUserPermission{{}})
		bad(t, err)
		_, err = up.PermissionIDsOfUser(ctx, 1)
		bad(t, err)
		err = up.ReplaceUserPermissionsGuarded(ctx, 1, 1, []uint{1}, "super")
		bad(t, err)
		err = up.PrecheckReplaceUserPermissions(ctx, 1, 1, []uint{1}, "super")
		bad(t, err)
	})

	t.Run("userDepartment", func(t *testing.T) {
		ud := NewUserDepartment()
		bad := want("userDepartment")
		var err error
		err = ud.Creates(ctx, []*model.UserDepartment{{}})
		bad(t, err)
		err = ud.DeleteByUser(ctx, 1)
		bad(t, err)
		_, err = ud.DepartmentsOfUser(ctx, 1)
		bad(t, err)
		_, err = ud.PrimaryDepartmentOfUser(ctx, 1)
		bad(t, err)
		_, err = ud.RowsOfUser(ctx, 1)
		bad(t, err)
		err = ud.ReplaceUserDepartments(ctx, 1, []*model.UserDepartment{{}})
		bad(t, err)
	})
}
