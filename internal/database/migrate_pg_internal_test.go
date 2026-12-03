package database

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

type sqlStateErr string

func (e sqlStateErr) Error() string    { return "SQLSTATE " + string(e) }
func (e sqlStateErr) SQLState() string { return string(e) }

func TestIsPGAlreadyExists(t *testing.T) {
	assert.True(t, isPGAlreadyExists(sqlStateErr("42723")), "42723（同名同参函数已定义）应命中")
	assert.True(t, isPGAlreadyExists(sqlStateErr("23505")), "23505（唯一键冲突）应命中")
	assert.True(t, isPGAlreadyExists(fmt.Errorf("wrapped: %w", sqlStateErr("42723"))), "包装后的 42723 应命中")

	assert.False(t, isPGAlreadyExists(sqlStateErr("42601")), "42601（语法错误）不应命中")
	assert.False(t, isPGAlreadyExists(errors.New("plain error")), "普通错误不应命中")
	assert.False(t, isPGAlreadyExists(nil), "nil 不应命中")
}
