//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestDiskSpace(t *testing.T) {
	space, ok := diskSpace(os.TempDir())
	require.True(t, ok, "statfs 应成功")
	require.Greater(t, space.total, uint64(0))
	require.LessOrEqual(t, space.avail, space.total)
	_, ok = diskSpace("/no/such/path-xyz")
	require.False(t, ok, "不可达路径应返回未知")
}

func TestPidAlive(t *testing.T) {
	require.True(t, pidAlive(os.Getpid()), "本进程应判定存活")
	require.False(t, pidAlive(0), "pid=0 是进程组哨兵值，不得按存活计")
	require.False(t, pidAlive(-1), "负 pid 不探测，按不存活处理")
}

func TestRunChildSignalExitCode(t *testing.T) {
	// 子进程自尽于 TERM：外壳按 shell 惯例以 128+15 退出，而非 255
	require.Equal(t, 143, runChild([]string{"sh", "-c", "kill -TERM $$"}))
}

func TestRunRoutesSignalForwardsAndAbandonsQueue(t *testing.T) {
	// 信号转发给在跑路的进程组、排队路不再启动并按同一信号计退出码：路 0 长睡占满槽、
	// 路 1 排队；路 0 启动后向本进程发 TERM——runRoutes 已 Notify 故本进程不死，
	// 信号转发到路 0 所在进程组。
	log := &startLog{}
	mkRoute := log.mk(map[string]string{"a": "sleep 30", "b": "echo b"})
	var code int
	stdout, stderr := captureStdio(t, func() {
		code = runRoutes([]route{{pkgs: []string{"a"}, slots: 1}, {pkgs: []string{"b"}, slots: 0}},
			func(r route) *exec.Cmd {
				if r.pkgs[0] == "a" {
					time.AfterFunc(100*time.Millisecond, func() {
						_ = unix.Kill(os.Getpid(), unix.SIGTERM)
					})
				}
				return mkRoute(r)
			}, -1)
	})
	require.Equal(t, 143, code, "128+15：在跑路被信号终止，排队路按同一信号计")
	assert.Empty(t, stdout, "排队路不得启动")
	assert.Empty(t, stderr)
	atB, _ := log.started("b")
	assert.True(t, atB.IsZero(), "排队路在信号后不应启动")
}

func TestRunRoutesSignalDuringStartStillForwarded(t *testing.T) {
	// 信号落在 Start 期间（pid 登记之前）：mk 在 start 内、Start 之前被调，此处同步向本进程发
	// TERM 并留出时间让转发器先于登记消费掉它（此时本路 pid 还是 0，转发器无从投递、信号也不
	// 重放）；登记后须按已到的信号立即补杀，否则该路照跑到底、整次调用可能返回 0。
	var sent time.Time
	code := runRoutes([]route{{pkgs: []string{"a"}, slots: 1}}, func(r route) *exec.Cmd {
		_ = unix.Kill(os.Getpid(), unix.SIGTERM)
		sent = time.Now()
		time.Sleep(100 * time.Millisecond)
		return exec.Command("sh", "-c", "sleep 5")
	}, -1)
	require.Equal(t, 143, code, "窗口内到达的信号须在登记后补杀：128+15，而非跑完返回 0")
	assert.Less(t, time.Since(sent), 3*time.Second, "该路应被立即补杀，而非跑完 sleep")
}

func TestRunChildSignalDuringStartStillForwarded(t *testing.T) {
	// 裸跑路径的同型登记窗：hook 在 Notify 之后、Start 之前被调——此处同步向本进程发 TERM 并留出
	// 时间让转发器先消费掉它（此时 cmd.Process 仍为 nil、无从投递，信号也不重放）；Start 成功后须按
	// 已到的信号立即补杀，否则子进程照跑到底、整次调用返回 0。
	var sent time.Time
	code := runChildHooked([]string{"sh", "-c", "sleep 5"}, func() {
		_ = unix.Kill(os.Getpid(), unix.SIGTERM)
		sent = time.Now()
		time.Sleep(100 * time.Millisecond)
	})
	require.Equal(t, 143, code, "窗口内到达的信号须在登记后补杀：128+15，而非跑完返回 0")
	assert.Less(t, time.Since(sent), 3*time.Second, "子进程应被立即补杀，而非跑完 sleep")
}
