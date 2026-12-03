package user

import (
	"reflect"
	"testing"
	"time"

	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/model"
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
}
