package auth

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"

	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	"server-api/testhelper"
)

// TestMain 手写形态（先例：含建表前置——RunMain 无 init 钩子）。进程
// 隔离派生库为空库，表存在假设不再成立——包级统一自建。无数据库时跳过
// 整包（本包不 import 面段薄包装：面无关包不得反向依赖面段包，测试同规）。
func TestMain(m *testing.M) {
	if err := testhelper.SetupTestWithDB(); err != nil {
		log.Printf("skip %s tests: setup failed: %v", "auth", err)
		os.Exit(0)
	}
	dao.SetupAccountTablesForTest()
	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}

// createTestUser 建一次性测试用户（三表用后清理；账号 ≤32 字符——users
// .account 列长约束）。
func createTestUser(t *testing.T, account, password string, role int8) {
	t.Helper()
	ctx := context.Background()
	db, _ := global.Database().Get("platform")
	cleanup := func() {
		var ids []uint
		db.Unscoped().Model(&model.User{}).Where("account = ?", account).Pluck("id", &ids)
		if len(ids) > 0 {
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
			db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
			db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	pwdHash, err := userutil.Sum(password)
	require.NoError(t, err)
	require.NoError(t, dao.NewUser().Create(ctx,
		[]int8{role},
		&model.User{
			Account:      account,
			Nickname:     "会话服务测试",
			Password:     pwdHash,
			State:        1,
			CheckedGenre: uint8(role),
		},
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
	))
}

// newGinCtx 登录服务依赖请求级 gin 上下文（解析 App 头构建登录日志元数据；
// 先例：面段 service_test 同形态）。
func newGinCtx() *gin.Context {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	gtx, _ := gin.CreateTestContext(w)
	gtx.Request = httptest.NewRequest("POST", "/user/account/auth/tokens", nil)
	return gtx
}

// miniUserSess 用户端差异件 + miniredis 自持 store（会话/refresh 两前缀、
// 进程内独占实例——不碰测试派生 db 槽，对包并行免疫；与生产同构：两 store
// 同实例不同键前缀）。测试不 import 面段薄包装（面无关包不得反向依赖面段包）。
func miniUserSess(t *testing.T) (*Session, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	sessionStore := jwtstore.NewSingleRedisStore(client)
	refreshStore := jwtstore.NewSingleRedisStore(client, jwtstore.WithSingleKeyPrefix("jwt:refresh:"))
	sess := &Session{
		Face: "user",
		LoginAllowed: func(_ context.Context, user *model.VWUser) bool {
			return user.CurrentRole() == attr.RoleUser
		},
		SessionStore:   func() (jwt.StatefulStore, error) { return sessionStore, nil },
		RefreshStore:   func() (jwt.StatefulStore, error) { return refreshStore, nil },
		KickOldRefresh: true,
	}
	return sess, mr
}

// failingSaveStore Save 注入失败的桩（其余委托内层真 store）：驱动
// 「写新失败」路径。
type failingSaveStore struct {
	inner   jwt.StatefulStore
	saveErr error
}

func (f *failingSaveStore) Save(ctx context.Context, userID uint, token string, expireTs int64) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.inner.Save(ctx, userID, token, expireTs)
}
func (f *failingSaveStore) Check(ctx context.Context, userID uint, token string) error {
	return f.inner.Check(ctx, userID, token)
}
func (f *failingSaveStore) Touch(ctx context.Context, userID uint, token string, idle time.Duration) error {
	return f.inner.Touch(ctx, userID, token, idle)
}
func (f *failingSaveStore) Remove(ctx context.Context, userID uint, token string) error {
	return f.inner.Remove(ctx, userID, token)
}
func (f *failingSaveStore) Clean(ctx context.Context, userID uint) error {
	return f.inner.Clean(ctx, userID)
}

// stubSaveSess 写新失败形态的 Session（RefreshStore 返回桩，包内层真 store）。
func stubSaveSess(sess *Session, saveErr error) *Session {
	stubbed := *sess
	stubbed.RefreshStore = func() (jwt.StatefulStore, error) {
		inner, err := sess.RefreshStore()
		if err != nil {
			return nil, err
		}
		return &failingSaveStore{inner: inner, saveErr: saveErr}, nil
	}
	return &stubbed
}

// TestLoginNonGinCtxNilHeaderNoPanic 未传请求头兜底：调用方不带
// WithUTMHeader（服务被请求链外复用的形态）时，登录日志 UTM 字段写零值，
// 不得 panic 登录主流程。
func TestLoginNonGinCtxNilHeaderNoPanic(t *testing.T) {
	helper.ResetSessionModeForTest()
	t.Cleanup(func() { helper.ResetSessionModeForTest() })

	loginAccount := "login-plainctx-t@t.com"
	createTestUser(t, loginAccount, "plainctx-pass-123", int8(attr.RoleUser))

	svc := &Service{}
	sess, _ := miniUserSess(t)
	entity, err := svc.Login(context.Background(), sess, &CreateTokenRequest{
		Account: loginAccount, Password: "plainctx-pass-123",
	})
	require.NoError(t, err)
	assert.NotEmpty(t, entity.AccessToken)
}

// TestRefreshRotationBuildFailureKeepsOld 轮换原子性：写新失败（Save 桩
// 注入错误）时旧凭证必须保留（用户可重试）——替代旧序「先删后建，失败
// 双失效强制重登」。
func TestRefreshRotationBuildFailureKeepsOld(t *testing.T) {
	helper.ResetSessionModeForTest()
	t.Cleanup(func() { helper.ResetSessionModeForTest() })

	loginAccount := "rotate-build-fail-t@t.com"
	createTestUser(t, loginAccount, "rotate-pass-123", int8(attr.RoleUser))

	ctx := context.Background()
	svc := &Service{}
	sess, _ := miniUserSess(t)
	req := &CreateTokenRequest{Account: loginAccount, Password: "rotate-pass-123"}
	entity, err := svc.Login(newGinCtx(), sess, req)
	require.NoError(t, err)
	require.NotEmpty(t, entity.RefreshToken)
	oldRefresh := entity.RefreshToken

	time.Sleep(1100 * time.Millisecond) // 防同秒签发确定性碰撞（新旧同串即轮换自消）

	// 写新失败注入：轮换应失败
	_, err = svc.RefreshToken(ctx, stubSaveSess(sess, errors.New("save injected failure")),
		&CreateTokenRefreshRequest{RefreshToken: oldRefresh})
	require.Error(t, err, "写新失败时轮换应失败")

	// 旧凭证仍可用（失败不双失效）
	entity2, err := svc.RefreshToken(ctx, sess,
		&CreateTokenRefreshRequest{RefreshToken: oldRefresh})
	require.NoError(t, err, "写新失败后旧凭证应保留可再刷")
	assert.NotEmpty(t, entity2.RefreshToken)
}

// TestRefreshTokenConcurrentRotationOnlyOneWins 并发轮换安全不变量
// （并发强互斥在现 store 接口下不可观测——Remove 的 CAS no-op 静默；
// 本用例锁安全不变量）：同 refresh token 并发轮换，至少一个成功；
// 全部完成后旧凭证必失效；成功者新凭证至少一个存活可用。
func TestRefreshTokenConcurrentRotationOnlyOneWins(t *testing.T) {
	helper.ResetSessionModeForTest()
	t.Cleanup(func() { helper.ResetSessionModeForTest() })

	loginAccount := "rotate-concurrent-t@t.com"
	createTestUser(t, loginAccount, "rotate-pass-123", int8(attr.RoleUser))

	ctx := context.Background()
	svc := &Service{}
	req := &CreateTokenRequest{Account: loginAccount, Password: "rotate-pass-123"}
	sess, _ := miniUserSess(t)
	entity, err := svc.Login(newGinCtx(), sess, req)
	require.NoError(t, err)
	oldRefresh := entity.RefreshToken

	time.Sleep(1100 * time.Millisecond)

	const n = 4
	results := make([]*TokenEntity, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = svc.RefreshToken(ctx, sess,
				&CreateTokenRefreshRequest{RefreshToken: oldRefresh})
		}(i)
	}
	close(start)
	wg.Wait()

	succeeded := 0
	var newTokens []string
	for i := 0; i < n; i++ {
		if errs[i] == nil {
			succeeded++
			require.NotNil(t, results[i])
			newTokens = append(newTokens, results[i].RefreshToken)
		}
	}
	require.Positive(t, succeeded, "并发轮换应至少一个成功")

	// 成功者新凭证至少一个存活：只读探测（经 RefreshToken 试刷会触发
	// 族吊销清槽——探测不得有副作用）；单槽覆盖语义下恰一个（最后写者）。
	var userID uint
	db, _ := global.Database().Get("platform")
	require.NoError(t, db.Model(&model.User{}).Where("account = ?", loginAccount).Pluck("id", &userID).Error)
	require.NotZero(t, userID)
	store, err := sess.RefreshStore()
	require.NoError(t, err)
	alive := 0
	for _, tk := range newTokens {
		if err := store.Check(ctx, userID, tk); err == nil {
			alive++
		}
	}
	assert.Positive(t, alive, "并发轮换成功者的新凭证至少一个存活可用")

	// 旧凭证终失效（破坏性断言殿后：此试刷触发族吊销，会清掉存活的新
	// 凭证——单槽面的重放即族吊销语义）
	time.Sleep(1100 * time.Millisecond)
	_, err = svc.RefreshToken(ctx, sess,
		&CreateTokenRefreshRequest{RefreshToken: oldRefresh})
	require.Error(t, err, "旧凭证在并发轮换后必失效")
}

// 编译期断言：桩 store 满足接口
var _ jwt.StatefulStore = (*failingSaveStore)(nil)

// miniAdminSess 管理端差异件 + miniredis 自持（多槽 zset——多端并存
// 语义），附 per-user 轮换互斥锁（SETNX）。
func miniAdminSess(t *testing.T) *Session {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	refreshStore := jwtstore.NewMultiRedisStore(client, jwtstore.WithMultiKeyPrefix("jwt:refresh:"))
	sessionStore := jwtstore.NewMultiRedisStore(client)
	return &Session{
		Face: "admin",
		LoginAllowed: func(_ context.Context, user *model.VWUser) bool {
			return user.CurrentRole() == attr.RoleSuper
		},
		SessionStore:   func() (jwt.StatefulStore, error) { return sessionStore, nil },
		RefreshStore:   func() (jwt.StatefulStore, error) { return refreshStore, nil },
		KickOldRefresh: false,
		RotateMutex:    redisRotateMutex(client, "admin"),
	}
}

// redisRotateMutex per-user 轮换互斥（SETNX TTL 10s；生产与测试同实现）。
func redisRotateMutex(client *goredis.Client, face string) func(ctx context.Context, userID uint) (release func(), acquired bool) {
	return func(ctx context.Context, userID uint) (func(), bool) {
		key := fmt.Sprintf("auth:rotate:%s:%d", face, userID)
		ok, err := client.SetNX(ctx, key, "1", 10*time.Second).Result()
		if err != nil || !ok {
			return func() {}, false
		}
		return func() { _ = client.Del(context.Background(), key).Err() }, true
	}
}

// TestAdminConcurrentRotationSingleWinner admin 多槽面并发轮换恰一胜出：
// 同 refresh token 两并发轮换（攻击者与持有者并发/网络重试双发）——
// 曾经 Check→Save→Remove 序下双过 Check、双 Save 分叉出两条长期有效
// 凭证谱系（族吊销永不触发、无失败信号）；轮换互斥后恰一成功、败者
// fail-secure 拒绝（不族吊销——胜者新凭证无辜）。
func TestAdminConcurrentRotationSingleWinner(t *testing.T) {
	helper.ResetSessionModeForTest()
	t.Cleanup(func() { helper.ResetSessionModeForTest() })

	loginAccount := "rotate-admin-concurrent@t.com"
	createTestUser(t, loginAccount, "rotate-pass-123", int8(attr.RoleSuper))

	ctx := context.Background()
	svc := &Service{}
	sess := miniAdminSess(t)
	entity, err := svc.Login(newGinCtx(), sess, &CreateTokenRequest{
		Account: loginAccount, Password: "rotate-pass-123",
	})
	require.NoError(t, err)
	oldRefresh := entity.RefreshToken
	time.Sleep(1100 * time.Millisecond)

	const n = 2
	results := make([]*TokenEntity, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = svc.RefreshToken(ctx, sess,
				&CreateTokenRefreshRequest{RefreshToken: oldRefresh})
		}(i)
	}
	close(start)
	wg.Wait()

	succeeded := 0
	var newTokens []string
	for i := 0; i < n; i++ {
		if errs[i] == nil {
			succeeded++
			newTokens = append(newTokens, results[i].RefreshToken)
		}
	}
	require.Equal(t, 1, succeeded, "并发轮换恰一胜出（互斥；败者 fail-secure 拒绝）——实际 %d 成功", succeeded)
	require.Len(t, newTokens, 1)

	// 胜者新凭证存活（只读探测）；旧凭证终失效
	var userID uint
	db, _ := global.Database().Get("platform")
	require.NoError(t, db.Model(&model.User{}).Where("account = ?", loginAccount).Pluck("id", &userID).Error)
	store, err := sess.RefreshStore()
	require.NoError(t, err)
	require.NoError(t, store.Check(ctx, userID, newTokens[0]), "胜者新凭证应存活")
	require.Error(t, store.Check(ctx, userID, oldRefresh), "旧凭证应已失效")
}

// TestLoginRecordsLoginAudit 登录链写审计列（最后登录时间与 IP）的回归守护。
func TestLoginRecordsLoginAudit(t *testing.T) {
	helper.ResetSessionModeForTest()
	t.Cleanup(func() { helper.ResetSessionModeForTest() })

	loginAccount := "login-audit-t@t.com"
	createTestUser(t, loginAccount, "audit-pass-123", int8(attr.RoleUser))

	sess, _ := miniUserSess(t)
	svc := &Service{}
	// 最后登录时间由被测代码在调用内部取，只断言它落在调用前后之间。两端各
	// 留 1 秒是库内时间列秒精度（写入时舍入到整秒）的余量，是常量、不随调用
	// 耗时变化——与调用前时刻比墙钟距离时，负载下登录耗时超过容差会假红。
	before := time.Now().Add(-time.Second)
	_, err := svc.Login(newGinCtx(), sess, &CreateTokenRequest{
		Account: loginAccount, Password: "audit-pass-123",
	}, WithClientIP("203.0.113.7"))
	after := time.Now().Add(time.Second)
	require.NoError(t, err)

	db, _ := global.Database().Get("platform")
	var got model.User
	require.NoError(t, db.Where("account = ?", loginAccount).First(&got).Error)

	require.NotNil(t, got.LastLoginAt, "登录应写入最后登录时间")
	assert.WithinRange(t, *got.LastLoginAt, before, after, "最后登录时间应由本次登录写入（落在登录调用前后之间）")
	assert.Equal(t, "203.0.113.7", got.LastLoginIP, "登录应写入最后登录 IP")
}
