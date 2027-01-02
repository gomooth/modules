// Package zeroguard 守卫语义的纯单测通道：dao 包是重档（TestMain 装配 DB），
// -short 档整包 skip、守卫回归在 CI 门禁不可见；本包无 TestMain、零装配，
// 进 -short 门。测试走「连接未注册」的真实生产路径——纯单测进程不装配任何
// 连接，New*() 经 global.Database().Get 报错自然落零值形态，与线上「连接
// 未注册/未就绪」同形；逐方法断言带模块名的 unavailable 前缀。工厂在连接
// 注册后不可达的 Unregister 模拟路径（含 -count=2 复跑复位）由 dao 包重档
// 测试覆盖（本地 test-full 口径），两处守卫同源。
package zeroguard

import (
	"context"
	"strings"
	"testing"

	"github.com/gomooth/framework/dbquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// TestZeroValueGuardsWithoutDB 零值 DAO 守卫语义（-short 可见）：全部 80 个
// 导出方法在零值 DAO 上报错而非 panic，错误以 rbac dao.<名>: database
// connection 开头——守卫文本拼错名与漏守卫同样红。
func TestZeroValueGuardsWithoutDB(t *testing.T) {
	ctx := context.Background()
	want := func(who string) func(t *testing.T, err error) {
		prefix := "rbac dao." + who + ": database connection"
		return func(t *testing.T, err error) {
			require.Error(t, err, "零值 DAO 应报错而非 panic")
			assert.True(t, strings.HasPrefix(err.Error(), prefix), "错误应以 %q 开头，实际: %s", prefix, err.Error())
		}
	}

	t.Run("department", func(t *testing.T) {
		d := dao.NewDepartment()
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
		m := dao.NewMenu()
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
		p := dao.NewPermission()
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
		r := dao.NewRole()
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
		ra := dao.NewRoleAuthorization()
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
		rd := dao.NewRoleDepartment()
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
		rm := dao.NewRoleMenu()
		bad := want("roleMenu")
		var err error
		err = rm.Creates(ctx, []*model.RoleMenu{{}})
		bad(t, err)
		err = rm.DeleteByRole(ctx, 1)
		bad(t, err)
	})

	t.Run("rolePermission", func(t *testing.T) {
		rp := dao.NewRolePermission()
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
		ur := dao.NewRbacUserRole()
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
		up := dao.NewRbacUserPermission()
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
		ud := dao.NewUserDepartment()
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
