package departments

import (
	"context"

	"github.com/gomooth/pkg/http/httpmodel"

	"server-api/modules/rbac/internal/dao"
)

// bindService 用户绑定查询出口（controller 复用 dao 形态转换）。
type bindService struct{}

// userDepartmentEntity 绑定项响应。
type userDepartmentEntity struct {
	httpmodel.ResponseModel

	DepartmentID uint `json:"departmentId" copy:"DepartmentID"`
	IsPrimary    bool `json:"isPrimary" copy:"IsPrimary"`
}

func (s *bindService) userDepartments(ctx context.Context, userID uint) ([]userDepartmentEntity, error) {
	rows, err := dao.NewUserDepartment().RowsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]userDepartmentEntity, 0, len(rows))
	for _, r := range rows {
		out = append(out, userDepartmentEntity{
			ID:           r.ID,
			DepartmentID: r.DepartmentID, IsPrimary: r.IsPrimary,
		})
	}
	return out, nil
}
