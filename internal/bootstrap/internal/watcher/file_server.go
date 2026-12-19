package watcher

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/fsnotify/fsnotify"
	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"
)

type server struct {
	// filenames 监听的文件名集合（绝对路径）：集合内文件的变更触发回调，
	// 同目录其他文件（编辑器临时文件、无关落盘）不触发
	filenames map[string]struct{}
	// dirs 待监听的目录清单（由文件集合所在目录去重）
	dirs []string

	f func(ev fsnotify.Event) error

	watcher *fsnotify.Watcher
}

// NewFileServer 监听一组配置文件：热重载的监听集合由加载链给出（主文件、
// 环境覆盖层与 .env，含启动时缺席、运行期才创建的），集合内任一文件的
// Write/Create 都触发回调，由回调决定是否重载。目录监听 + 文件名集合过滤：
// 集合内的文件此刻不存在也不影响——创建落盘的 Create 事件同样命中。
func NewFileServer(_ context.Context, filenames []string, cb func(ev fsnotify.Event) error) app.IApp {
	set := make(map[string]struct{}, len(filenames))
	dirs := make([]string, 0, len(filenames))
	seen := make(map[string]struct{}, len(filenames))
	for _, name := range filenames {
		if name == "" {
			continue
		}
		set[name] = struct{}{}
		dir := filepath.Dir(name)
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	return &server{
		filenames: set,
		dirs:      dirs,
		f:         cb,
	}
}

func (s *server) Start(_ context.Context) error {
	if len(s.filenames) == 0 {
		return xerror.New("filenames is empty")
	}

	var err error
	if s.watcher, err = fsnotify.NewWatcher(); err != nil {
		return xerror.Wrap(err, "file watch failed")
	}

	go func() {
		for {
			select {
			case event, ok := <-s.watcher.Events:
				if !ok {
					return
				}

				slog.Debug("file event", "name", event.Name, "op", event.Op)
				if _, ok := s.filenames[event.Name]; ok {
					if err := s.f(event); nil != err {
						slog.Error("file charged, watch handle failed", "name", event.Name, "err", err)
					}
				}
			case err, ok := <-s.watcher.Errors:
				if !ok {
					return
				}
				slog.Error("file watch error", "err", err)
			}
		}
	}()

	// 监听配置文件所在目录而非文件本身：编辑器原子保存（rename/删除重建）
	// 会更换 inode，文件级监听随之静默失效；目录监听 + 文件名集合过滤在
	// 所有平台都稳定。多文件常同居一个目录（主文件、覆盖层与 .env），目录
	// 先去重避免重复监听
	for _, dir := range s.dirs {
		if err := s.watcher.Add(dir); nil != err {
			// 失败关停：Close 关闭事件通道、事件 goroutine 随之退出（Add
			// 失败不残留监听资源）
			_ = s.watcher.Close()
			return err
		}
	}

	slog.Info("file watch server starting...")
	return nil
}

func (s *server) Shutdown(_ context.Context) error {
	return s.watcher.Close()
}
