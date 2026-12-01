package health

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/internal/global"
)

func TestGetBuildInfo(t *testing.T) {
	orig := global.BuildParam
	defer func() { global.BuildParam = orig }()

	global.BuildParam = global.AppBuildParam{
		Version:   "v1.0",
		BuildTime: "2026-07-03",
		GitCommit: "abc1234",
	}

	svc := Service{}
	info := svc.getBuildInfo()
	assert.Equal(t, "v1.0", info.Version)
	assert.Equal(t, "2026-07-03", info.BuildTime)
	assert.Equal(t, "abc1234", info.GitCommit)
}

func TestGetBuildInfo_EmptyFields(t *testing.T) {
	orig := global.BuildParam
	defer func() { global.BuildParam = orig }()

	global.BuildParam = global.AppBuildParam{}

	svc := Service{}
	info := svc.getBuildInfo()
	assert.Equal(t, "unknown", info.Version)
	assert.Equal(t, "unknown", info.BuildTime)
	assert.Equal(t, "unknown", info.GitCommit)
}

func TestCheckSystem_ReportsRuntimeMetrics(t *testing.T) {

	svc := Service{}
	result := svc.checkSystem()
	assert.Equal(t, StatusOK, result.Status)
	assert.GreaterOrEqual(t, result.Goroutines, 1)
	assert.Less(t, result.Goroutines, 10000)
	assert.Greater(t, result.MemoryMB, float64(0))
}

func TestCheckAllDBs_Disabled(t *testing.T) {
	orig := global.Config().Data.Persistent.Enabled
	defer func() { global.Config().Data.Persistent.Enabled = orig }()

	global.Config().Data.Persistent.Enabled = false

	svc := Service{}
	result := svc.checkAllDBs(context.Background())
	assert.Equal(t, StatusSkip, result.Status)
	assert.Equal(t, "disabled", result.Detail)
}

func TestCheckAllDBs_NoConnections(t *testing.T) {
	orig := global.Config().Data.Persistent.Enabled
	defer func() { global.Config().Data.Persistent.Enabled = orig }()

	global.Config().Data.Persistent.Enabled = true

	svc := Service{}
	result := svc.checkAllDBs(context.Background())
	assert.Equal(t, StatusSkip, result.Status)
	assert.Equal(t, "no connections registered", result.Detail)
}

func TestCheckSingleDB_GetError(t *testing.T) {

	svc := Service{}
	result := svc.checkSingleDB(context.Background(), "nonexistent_db")
	assert.Equal(t, StatusFail, result.Status)
	assert.Contains(t, result.Detail, "not registered")
}

func TestCheckRedis_Disabled(t *testing.T) {
	orig := global.Config().Data.Redis.Enabled
	defer func() { global.Config().Data.Redis.Enabled = orig }()

	global.Config().Data.Redis.Enabled = false

	svc := Service{}
	result := svc.checkRedis(context.Background())
	assert.Equal(t, StatusSkip, result.Status)
	assert.Equal(t, "disabled", result.Detail)
}

func TestLiveness(t *testing.T) {
	orig := global.BuildParam
	defer func() { global.BuildParam = orig }()

	global.BuildParam = global.AppBuildParam{
		Version:   "v1.0",
		BuildTime: "2026-07-03",
		GitCommit: "abc1234",
	}

	svc := Service{}
	resp := svc.Liveness()
	assert.Equal(t, OK, resp.Status)
	assert.Equal(t, "v1.0", resp.Build.Version)
}

func TestReadiness_DBDisabled(t *testing.T) {
	origDB := global.Config().Data.Persistent.Enabled
	origRedis := global.Config().Data.Redis.Enabled
	defer func() {
		global.Config().Data.Persistent.Enabled = origDB
		global.Config().Data.Redis.Enabled = origRedis
	}()

	global.Config().Data.Persistent.Enabled = false
	global.Config().Data.Redis.Enabled = false

	svc := Service{}
	resp := svc.Readiness(context.Background())
	assert.Equal(t, OK, resp.Status) // system always ok
	dbCheck := resp.Checks["database"].(GroupCheckResult)
	assert.Equal(t, StatusSkip, dbCheck.Status)
	redisCheck := resp.Checks["redis"].(CheckResult)
	assert.Equal(t, StatusSkip, redisCheck.Status)
	sysCheck := resp.Checks["system"].(CheckResult)
	assert.Equal(t, StatusOK, sysCheck.Status)
}

func TestDetermineOverallStatus_AllOK(t *testing.T) {
	checks := map[string]any{
		"database": GroupCheckResult{Status: StatusOK, Items: map[string]CheckResult{"platform": {Status: StatusOK}}},
		"redis":    CheckResult{Status: StatusOK},
		"system":   CheckResult{Status: StatusOK},
	}
	assert.Equal(t, OK, determineOverallStatus(checks))
}

func TestDetermineOverallStatus_WithFail(t *testing.T) {
	checks := map[string]any{
		"database": GroupCheckResult{Status: StatusOK, Items: map[string]CheckResult{"platform": {Status: StatusOK}}},
		"redis":    CheckResult{Status: StatusFail, Detail: "connection refused"},
		"system":   CheckResult{Status: StatusOK},
	}
	assert.Equal(t, Fail, determineOverallStatus(checks))
}

func TestDetermineOverallStatus_WithGroupFail(t *testing.T) {
	checks := map[string]any{
		"database": GroupCheckResult{Status: StatusFail, Items: map[string]CheckResult{
			"platform":      {Status: StatusOK},
			"localPlatform": {Status: StatusFail, Detail: "connection refused"},
		}},
		"redis":  CheckResult{Status: StatusOK},
		"system": CheckResult{Status: StatusOK},
	}
	assert.Equal(t, Fail, determineOverallStatus(checks))
}

func TestDetermineOverallStatus_AllSkip(t *testing.T) {
	checks := map[string]any{
		"database": GroupCheckResult{Status: StatusSkip, Detail: "disabled"},
		"redis":    CheckResult{Status: StatusSkip, Detail: "disabled"},
		"system":   CheckResult{Status: StatusOK},
	}
	assert.Equal(t, OK, determineOverallStatus(checks))
}

func TestPing(t *testing.T) {
	svc := Service{}
	resp := svc.Ping()
	assert.Equal(t, "pong", resp.Message)
}
