package dao

import (
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"
)

// replaceJoinRows 关联表全量替换通用事务体（差集三段式+复活：存在性校验
// →删差（软删）→增差（同键软删行复活否则新建）——调用方已在事务内）。
// owner 列=归属键（role_id/user_id）；join 列=被关联资源列。
func replaceJoinRows(
	tx *gorm.DB,
	ownerID uint, ownerCol string, targetIDs []uint,
	entity any, joinCol string,
	newRow func(targetID uint) any,
) error {
	current := make(map[uint]bool)
	var curIDs []uint
	if err := tx.Model(entity).Where(ownerCol+" = ?", ownerID).
		Pluck(joinCol, &curIDs).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	for _, id := range curIDs {
		current[id] = true
	}
	target := make(map[uint]bool)
	for _, id := range targetIDs {
		target[id] = true
	}

	var toDel []uint
	for id := range current {
		if !target[id] {
			toDel = append(toDel, id)
		}
	}
	if len(toDel) > 0 {
		if err := tx.Where(ownerCol+" = ? AND "+joinCol+" IN ?", ownerID, toDel).
			Delete(entity).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
	}

	for tid := range target {
		if current[tid] {
			continue
		}
		var revived int64
		if err := tx.Unscoped().Model(entity).
			Where(ownerCol+" = ? AND "+joinCol+" = ?", ownerID, tid).
			Count(&revived).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		if revived > 0 {
			if err := tx.Unscoped().Model(entity).
				Where(ownerCol+" = ? AND "+joinCol+" = ?", ownerID, tid).
				Update("deleted_at", nil).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
			continue
		}
		if err := tx.Create(newRow(tid)).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
	}
	return nil
}

// uniqueIDs 去重保序（存在性校验按集合语义——请求重复 id 不误报不存在）。
func uniqueIDs(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
