package crontab

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gomooth/framework/app"
	"github.com/gomooth/pkg/job"
	"github.com/gomooth/xerror"
	"github.com/robfig/cron/v3"

	"server-api/internal/config"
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

// jobTimeoutOf 解析单轮任务超时：任务级 > 配置 [job].timeout > 缺省 DefaultJobTimeout；
// 返回 0 表示关闭超时。
func jobTimeoutOf(j registry.Job) time.Duration {
	if j.Timeout > 0 {
		return j.Timeout
	}
	cfg := config.Current().Job.Timeout
	if cfg == nil {
		return config.DefaultJobTimeout
	}
	if *cfg <= 0 {
		return 0
	}
	return time.Duration(*cfg) * time.Second
}

// wrap 组装 pkg 任务包装链并适配任务体（name 传任务真名；超时为 0 时包装选项忽略）。
func (s server) wrap(j registry.Job) cron.Job {
	wrapper := job.NewCronJobWrapper(
		job.WrapWithLogger(global.Log),
		job.WrapWithFailedSaver(s.failedSaverFor(j.Name)),
		job.WrapWithTimeout(jobTimeoutOf(j)),
	)
	return wrapper.FromCommandJob(s.ctx, j.Name, funcJob{
		name: j.Name,
		run:  j.Run,
		log:  global.Log,
	})
}

func (s server) register(j registry.Job) error {
	eid, err := s.c.AddJob(j.Spec, s.decorate(j.Name, s.wrap(j)))
	if nil != err {
		return xerror.Wrap(err, "cronjob register failed: "+j.Name)
	}

	slog.Info("cronjob register success", "name", j.Name, "entryID", int(eid))
	return nil
}

// decorate 外层装饰器（含同进程互斥）：pkg 包装链（重试/日志/失败落库/执行
// 指标 job.run.total）之外再包任务名级进程互斥与分布式锁——同进程上一轮未
// 结束或锁占=本轮跳过（inner 不被调用，pkg 执行统计/轮次 span 均不触发）；
// locker 不可用=无锁照跑（同进程互斥仍生效）。
func (s server) decorate(name string, j cron.Job) cron.Job {
	return lockedJob{name: name, inner: j}
}

// runningRounds 任务名级进程互斥表（键=任务名，值=*sync.Mutex）：
// 分布式锁单例对同一实例同键可重入，调度器每轮新起协程，轮次耗时超过
// 调度间隔即同进程两轮并发；条目不回收——任务名是注册期有限集。
var runningRounds sync.Map

// errRoundStillRunning 同进程上一轮未结束而跳过本轮时的原因标识。
var errRoundStillRunning = errors.New("previous round still running in this process")

// lockedJob 锁外层装饰的 cron.Job。
type lockedJob struct {
	name  string
	inner cron.Job
}

func (l lockedJob) Run() {
	mu, _ := runningRounds.LoadOrStore(l.name, &sync.Mutex{})
	if !mu.(*sync.Mutex).TryLock() {
		skipWarn("jobTask:"+l.name, l.name, errRoundStillRunning)
		return
	}
	defer mu.(*sync.Mutex).Unlock()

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

// skipWarn 跳过轮次告警通道：同进程重叠跳过与分布式锁占跳过共用同一文案与
// 按键限频计数；调用点在轮次外层装饰器与锁注入缝，尚未进入轮次 span，无
// 轮次 ctx 可带，使用 plain Warn。
func skipWarn(key, name string, cause error) {
	if warn, count := lockSkipWarn(key); warn {
		slog.Warn("cronjob get lock failed, skip this round", "name", name, "key", key, "err", cause, "skipped", count)
	}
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
		//（Warn 按任务键限频：常态被持逐轮刷屏，见 skipWarn / lockSkipWarn）。
		skipWarn(key, name, err)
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

// funcJob 将 registry 的 Run 函数适配为 job.ICommandJob。
//
// recover 必须置于包装链最内层：pkg job 包装链的 failedSaver 只在任务返回错误时触发，
// 其外层自带 recover 在 panic 分支只记日志与指标、不会登记失败表；在适配器内捕获并转为
// error 交回包装链，panic 轮即可与其他失败统一落 failed_jobs。
//
// 超时语义：超时保证的是「到点即落失败记录」而不是终止任务体——Go 无法强杀协程，任务体
// 不读传入的 ctx 时其协程会继续跑到自行结束，其间该任务的进程互斥已随本轮返回而释放、
// 下一轮可以开始。
type funcJob struct {
	name string
	run  func(context.Context) error
	log  *slog.Logger
}

func (f funcJob) Run(ctx context.Context, _ ...string) error {
	done := make(chan error, 1)
	go func() { done <- f.runGuarded(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err() // 任务体不响应取消：到点即返回，任务体协程继续跑到自行结束
	}
}

func (f funcJob) runGuarded(ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = xerror.Errorf("panic: %v (job %q)", r, f.name)
			attrs := []any{"job", f.name, "panic", r, "stack", string(debug.Stack())}
			if f.log != nil {
				f.log.ErrorContext(ctx, "cronjob panic", attrs...)
			} else {
				slog.ErrorContext(ctx, "cronjob panic", attrs...)
			}
		}
	}()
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
		Errors:  failedstore.FailureReason(err),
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
