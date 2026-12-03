package crontab

import (
	"time"

	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/gomooth/framework/app"
	"github.com/gomooth/pkg/job"
	"github.com/gomooth/xerror"
	"github.com/robfig/cron/v3"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

// tryLockFunc 锁获取注入缝（钉死单一签名）：
//   - ok=true：拿到锁，release 为解锁闭包（调用方 defer）；
//   - ok=false 且 err=nil：锁被他持，本轮跳过；
//   - err!=nil：locker 不可用（未启用等），无锁照跑。
type tryLockFunc func(name string) (release func(), ok bool, err error)

// tryLock 默认实现走 global.Locker()；测试替换 + t.Cleanup 复位。
var tryLock tryLockFunc = defaultTryLock

type server struct {
	ctx context.Context
	c   *cron.Cron
}

func New(ctx context.Context) app.IApp {
	return &server{
		ctx: ctx,
		c:   cron.New(),
	}
}

func (s server) Start(_ context.Context) error {
	slog.Info("cronjob server starting...")

	// locker 未启用：任务将无锁照跑（decorate err 分支）——多实例部署会
	// 重复执行，启动告警一条。
	if _, err := global.Locker(); err != nil {
		slog.Warn("cronjob locker unavailable, jobs run without distributed lock (多实例部署需启用 locker)", "err", err)
	}

	// 经 registry 装配清单注册定时任务：表达式非法即启动失败（fail-loud）
	// ——任务静默缺失是批处理假成功（运行态看似正常而该任务永不执行）
	for _, j := range registry.Jobs() {
		if err := s.register(j); err != nil {
			return err
		}
	}

	s.c.Start()
	slog.Info("cronjob server started")
	return nil
}

func (s server) register(j registry.Job) error {
	// jobName：pkg FromCommandJob 第二参直传真名（旧 %T 前置修复退役）。
	wrapper := job.NewCronJobWrapper(
		job.WrapWithLogger(global.Log),
		job.WrapWithFailedSaver(s.failedSaverFor(j.Name)),
	)

	eid, err := s.c.AddJob(j.Spec, s.decorate(j.Name, wrapper.FromCommandJob(s.ctx, j.Name, funcJob{j.Run})))
	if nil != err {
		return xerror.Wrap(err, "cronjob register failed: "+j.Name)
	}

	slog.Info("cronjob register success", "name", j.Name, "entryID", int(eid))
	return nil
}

// decorate 外层装饰器（裁定 #14）：pkg 包装链（重试/日志/失败落库/执行
// 指标 job.run.total）之外再包分布式锁——锁占=本轮跳过（inner 不被调用，
// pkg 执行统计/轮次 span 均不触发）；locker 不可用=无锁照跑。
func (s server) decorate(name string, j cron.Job) cron.Job {
	return lockedJob{name: name, inner: j}
}

// lockedJob 锁外层装饰的 cron.Job。
type lockedJob struct {
	name  string
	inner cron.Job
}

func (l lockedJob) Run() {
	release, ok, err := tryLock(l.name)
	switch {
	case err != nil:
		// locker 不可用（未启用等）：无锁照跑（Start() 已告警一条，不再
		// 逐轮刷屏）。
	case !ok:
		// 锁被他持：本轮跳过——inner 不被调用（外层位置保证 pkg 执行
		// 统计/轮次 span 同样不触发）。
		return
	default:
		defer release()
	}

	l.inner.Run()
}

// lockSkipWarnStep 锁占跳过告警步长（audit writer drops 同款：首条即报、
// 此后每 256 条一条——多实例下「锁被他持」是常态轮替信号，逐轮打 Warn
// 会刷屏）。
const lockSkipWarnStep = 256

// lockSkipCounts 包级 per-key 锁占跳过计数（key=锁键含任务名；进程重启
// 归零可接受——drops 同语义）。
var lockSkipCounts sync.Map

// lockSkipWarn 锁占跳过告警判定：计数自增后按步长取模（n%step==1——
// 首条即报、此后每 step 条一条）。
func lockSkipWarn(key string) (warn bool, count int64) {
	v, _ := lockSkipCounts.LoadOrStore(key, &atomic.Int64{})
	n := v.(*atomic.Int64).Add(1)
	return n%lockSkipWarnStep == 1, n
}

// defaultTryLock tryLock 默认实现：global.Locker() 取锁实例（未启用返回
// err——照跑分支）；锁键 jobTask:{任务名}。Lock/UnLock 均用
// context.Background()：注入缝无轮次 ctx 可传，且解锁不得用已取消的
// 轮次 ctx（失败落库 WithoutCancel 同款理由）。
func defaultTryLock(name string) (func(), bool, error) {
	lk, err := global.Locker()
	if err != nil {
		return nil, false, err
	}

	key := "jobTask:" + name
	if err := lk.Lock(context.Background(), key); err != nil {
		// 拿不到锁（被他持/Redis 故障）：归入「本轮跳过」分支——err 分支
		// 语义是「locker 不可用=照跑」，真实原因在此记日志不上抛
		//（Warn 按任务键限频：常态被持逐轮刷屏，见 lockSkipWarn）。
		if warn, count := lockSkipWarn(key); warn {
			slog.Warn("cronjob get lock failed, skip this round", "name", name, "key", key, "err", err, "skipped", count)
		}
		return nil, false, nil
	}

	return func() { _ = lk.UnLock(context.Background(), key) }, true, nil
}

// failedSaverFor 返回绑定任务名的失败落库闭包（落库 JobName 绑死真名）。
func (s server) failedSaverFor(name string) func(ctx context.Context, jobName string, in []string, err error) {
	return func(ctx context.Context, jobName string, in []string, err error) {
		s.failedSaver(ctx, name, in, err)
	}
}

// funcJob 将 registry 的 Run 函数适配为 job.ICommandJob
type funcJob struct {
	run func(context.Context) error
}

func (f funcJob) Run(ctx context.Context, _ ...string) error {
	return f.run(ctx)
}

// failedSaver 失败落库（pkg job v0.4.0 契约：ctx 即该轮次链路——失败记录
// 与轮次 span 同 trace）。超时/停机取消的轮次 ctx 先经 WithoutCancel 剥离
// 取消传播（链路值保留）：落库在已取消 ctx 下必然失败，而失败记录恰在
// 超时/停机路径最需留痕（pkg 侧 v0.4.1 起回调内已修，此处兜底幂等无害）。
func (s server) failedSaver(ctx context.Context, jobName string, in []string, err error) {
	ctx = context.WithoutCancel(ctx)
	db, derr := global.Database().Get("platform")
	if nil != derr {
		slog.ErrorContext(ctx, "cronjob failed saver get db failed", "err", derr)
		return
	}

	argsBytes, _ := json.Marshal(in)
	payloadBytes, _ := json.Marshal(xerror.ParsePayload(err))

	if serr := failedstore.SaveJobFailure(ctx, db, failedstore.JobFailure{
		Name:    jobName,
		Args:    string(argsBytes),
		Payload: string(payloadBytes),
		Errors:  xerror.StackTrace(err),
	}); serr != nil {
		slog.ErrorContext(ctx, "cronjob failed saver failed", "err", serr)
	}
}

// cronShutdownWaitTimeout 停机等待在跑任务的上限：robfig/cron 的 Stop()
// 返回结束 ctx（在跑轮次收尾后 Done）——等待它而非硬杀（在跑轮次被杀
// 则失败不落库，恰是最需留痕的路径）；超时放弃并告警。
const cronShutdownWaitTimeout = 10 * time.Second

func (s server) Shutdown(_ context.Context) error {
	defer slog.Info("cronjob server stop")

	if s.c != nil {
		stopCtx := s.c.Stop()
		select {
		case <-stopCtx.Done():
		case <-time.After(cronShutdownWaitTimeout):
			slog.Warn("cronjob shutdown wait timeout, in-flight job abandoned")
		}
	}

	return nil
}
