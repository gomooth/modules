package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/stretchr/testify/require"
)

// runReplaceThenWrite 完整流程：建文件 → 启动监听 → 以指定方式替换文件
// → 清空替换期事件 → 对替换后的新文件再写一次，断言监听仍能感知。
// 「后续写」发生在新 inode 上：监听若绑定旧 inode（历史缺陷），此处必超时。
func runReplaceThenWrite(t *testing.T, replace func(filename string)) {
	t.Helper()

	dir := t.TempDir()
	filename := filepath.Join(dir, "config.toml")
	require.NoError(t, os.WriteFile(filename, []byte("v=1"), 0o644))

	fired := make(chan struct{}, 16)
	svr := NewFileServer(context.Background(), []string{filename}, func(ev fsnotify.Event) error {
		fired <- struct{}{}
		return nil
	})
	require.NoError(t, svr.Start(context.Background()))
	t.Cleanup(func() { _ = svr.Shutdown(context.Background()) })

	replace(filename)

	// 清空替换阶段可能产生的事件，让断言聚焦「新 inode 上的后续写」
	time.Sleep(200 * time.Millisecond)
	for {
		select {
		case <-fired:
		default:
			goto written
		}
	}
written:
	require.NoError(t, os.WriteFile(filename, []byte("v=3"), 0o644))

	select {
	case <-fired:
		// 新 inode 上的写被感知：监听在替换后仍有效
	case <-time.After(3 * time.Second):
		t.Fatal("替换后对文件的后续写未被感知：监听仍绑定旧 inode")
	}
}

// TestFileServerWatchAfterRenameReplace 验证「临时文件 + rename 替换」（编辑器原子保存）
// 之后，监听仍能感知新文件上的后续写。历史缺陷。
func TestFileServerWatchAfterRenameReplace(t *testing.T) {
	runReplaceThenWrite(t, func(filename string) {
		tmp := filename + ".tmp"
		require.NoError(t, os.WriteFile(tmp, []byte("v=2"), 0o644))
		require.NoError(t, os.Rename(tmp, filename))
	})
}

// TestFileServerWatchAfterRemoveRecreate 验证「删除后重建」的保存形态之后，
// 监听仍能感知新文件上的后续写（inode 必然更换的形态）。
func TestFileServerWatchAfterRemoveRecreate(t *testing.T) {
	runReplaceThenWrite(t, func(filename string) {
		require.NoError(t, os.Remove(filename))
		require.NoError(t, os.WriteFile(filename, []byte("v=2"), 0o644))
	})
}

// TestFileServerWatchIgnoresFilesOutsideSet 监听集合外的文件不触发回调：
// 同目录其他文件（编辑器临时文件、无关落盘）的变更不得误触发重载；集合
// 内文件写入仍触发。
func TestFileServerWatchIgnoresFilesOutsideSet(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "a.toml")
	require.NoError(t, os.WriteFile(main, []byte("v=1"), 0o644))
	other := filepath.Join(dir, "other.toml")
	require.NoError(t, os.WriteFile(other, []byte("v=1"), 0o644))

	fired := make(chan struct{}, 16)
	svr := NewFileServer(context.Background(), []string{main}, func(ev fsnotify.Event) error {
		fired <- struct{}{}
		return nil
	})
	require.NoError(t, svr.Start(context.Background()))
	t.Cleanup(func() { _ = svr.Shutdown(context.Background()) })

	// 集合外文件写入：回调不得触发（留出事件送达窗口再查）
	require.NoError(t, os.WriteFile(other, []byte("v=2"), 0o644))
	time.Sleep(300 * time.Millisecond)
	select {
	case <-fired:
		t.Fatal("集合外文件的变更触发了回调：文件名集合过滤未生效")
	default:
	}

	// 集合内文件写入：触发
	require.NoError(t, os.WriteFile(main, []byte("v=2"), 0o644))
	select {
	case <-fired:
	case <-time.After(3 * time.Second):
		t.Fatal("集合内文件的变更未触发回调")
	}
}
