package core

import (
	"context"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
)

// ScopeContext 数据权限上下文（显式接入范式
// buildFilter 显式拼接，不做全局拦截）：
//   - IsSuper=true：无限制（消费方跳过部门过滤）
//   - Strategy=DataScopeAll：无限制（DeptIDs 恒空——语义与 super 对称）
//   - 其余策略：DeptIDs=可见部门 id 集；**空集=空可见**（不回退全量——
//     fail-secure 方向）
type ScopeContext struct {
	IsSuper  bool
	Strategy attr.DataScope
	DeptIDs  []uint
}

// Unrestricted 是否无部门限制（super 或全部策略）。
func (s ScopeContext) Unrestricted() bool {
	return s.IsSuper || s.Strategy == attr.DataScopeAll
}

// ScopeOf 解析用户数据权限：各角色按各自 DataScope 解析部门集后取并集
// （全部>自定义>及下级>本部门——Strategy 恒为最宽角色策略，供展示与判断）。
func ScopeOf(ctx context.Context, userID uint) (ScopeContext, error) {
	roles, err := RolesOfUserCached(ctx, userID)
	if err != nil {
		return ScopeContext{}, err
	}

	out := ScopeContext{Strategy: attr.DataScopeSelfDept}
	// 无角色=最窄（空集语义）
	for _, r := range roles {
		if r.Title == RoleSuper {
			out.IsSuper = true
			out.Strategy = attr.DataScopeAll
			out.DeptIDs = nil
			return out, nil
		}
		if widerScope(out.Strategy, r.DataScope) {
			out.Strategy = r.DataScope
		}
	}

	// 无角色=无数据权限（空集——部门绑定不构成授权）
	if len(roles) == 0 {
		return out, nil
	}

	// 全部策略：无集（无限制）
	if out.Strategy == attr.DataScopeAll {
		return out, nil
	}

	// 部门集解析：各角色按各自策略并入同一集合（去重）
	depts, err := dao.NewDepartment().All(ctx)
	if err != nil {
		return ScopeContext{}, err
	}
	bound, err := boundDeptIDs(ctx, userID)
	if err != nil {
		return ScopeContext{}, err
	}
	// 绑定部门（多绑定全取——本部门的「本」含兼职绑定）
	set := make(map[uint]struct{}, len(bound))
	ids := make([]uint, 0, len(bound))
	add := func(id uint) {
		if _, ok := set[id]; !ok {
			set[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	customSeen := false
	for _, r := range roles {
		switch r.DataScope {
		case attr.DataScopeCustom:
			customSeen = true
		case attr.DataScopeSelfDeptAndChildren:
			for _, b := range bound {
				add(b)
				for _, d := range DescendantIDs(depts, b) {
					add(d)
				}
			}
		case attr.DataScopeSelfDept:
			for _, b := range bound {
				add(b)
			}
		}
	}
	// 自定义集：按用户取各自定义角色的集合并集（一次性查询；角色-部门
	// 行只存在于自定义角色，与逐角色解析等价）
	if customSeen {
		custom, err := dao.NewRoleDepartment().DepartmentIDsOfUser(ctx, userID)
		if err != nil {
			return ScopeContext{}, err
		}
		for _, id := range custom {
			add(id)
		}
	}
	out.DeptIDs = ids
	return out, nil
}

// widerScope 策略宽度比较（全部 > 自定义 > 及下级 > 本部门）。
func widerScope(cur, cand attr.DataScope) bool {
	return scopeWidth(cand) > scopeWidth(cur)
}

func scopeWidth(s attr.DataScope) int {
	switch s {
	case attr.DataScopeAll:
		return 4
	case attr.DataScopeCustom:
		return 3
	case attr.DataScopeSelfDeptAndChildren:
		return 2
	default: // DataScopeSelfDept 及未定义
		return 1
	}
}

// boundDeptIDs 用户绑定的启用部门 id 集。
func boundDeptIDs(ctx context.Context, userID uint) ([]uint, error) {
	depts, err := dao.NewUserDepartment().DepartmentsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(depts))
	for _, d := range depts {
		ids = append(ids, d.ID)
	}
	return ids, nil
}
