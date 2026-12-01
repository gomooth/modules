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

// ScopeOf 解析用户数据权限（多角色取最宽：全部>自定义>及下级>本部门——
// 并集语义：用户持多角色时以最宽角色的策略为基准、自定义集取并集）。
func ScopeOf(ctx context.Context, userID uint) (ScopeContext, error) {
	roles, err := RolesOfUserCached(ctx, userID)
	if err != nil {
		return ScopeContext{}, err
	}

	out := ScopeContext{Strategy: attr.DataScopeSelfDept}
	// 无角色=最窄（空集语义）
	seenCustom := false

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
		if r.DataScope == attr.DataScopeCustom {
			seenCustom = true
		}
	}

	// 无角色=无数据权限（空集——部门绑定不构成授权）
	if len(roles) == 0 {
		return out, nil
	}

	// 全部策略：无集
	if out.Strategy == attr.DataScopeAll {
		return out, nil
	}

	// 部门集解析
	depts, err := dao.NewDepartment().All(ctx)
	if err != nil {
		return ScopeContext{}, err
	}

	switch out.Strategy {
	case attr.DataScopeSelfDept:
		// 绑定部门（多绑定全取——本部门的「本」含兼职绑定）
		bound, err := boundDeptIDs(ctx, userID)
		if err != nil {
			return ScopeContext{}, err
		}
		out.DeptIDs = bound
		return out, nil

	case attr.DataScopeSelfDeptAndChildren:
		bound, err := boundDeptIDs(ctx, userID)
		if err != nil {
			return ScopeContext{}, err
		}
		set := make(map[uint]struct{}, len(bound))
		ids := make([]uint, 0, len(bound))
		for _, b := range bound {
			if _, ok := set[b]; !ok {
				set[b] = struct{}{}
				ids = append(ids, b)
			}
			for _, d := range DescendantIDs(depts, b) {
				if _, ok := set[d]; !ok {
					set[d] = struct{}{}
					ids = append(ids, d)
				}
			}
		}
		out.DeptIDs = ids
		return out, nil

	case attr.DataScopeCustom:
		_ = seenCustom
		ids, err := dao.NewRoleDepartment().DepartmentIDsOfUser(ctx, userID)
		if err != nil {
			return ScopeContext{}, err
		}
		out.DeptIDs = ids
		return out, nil
	}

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
