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
	filename string
	f        func(ev fsnotify.Event) error

	watcher *fsnotify.Watcher
}

func NewFileServer(_ context.Context, filename string, cb func(ev fsnotify.Event) error) app.IApp {
	return &server{
		filename: filename,
		f:        cb,
	}
}

func (s *server) Start(_ context.Context) error {
	if len(s.filename) == 0 {
		return xerror.New("filename is empty")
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
				if event.Name == s.filename {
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

	// 监听配置文件所在目录而非文件本身：编辑器原子保存（rename/删除重建）会更换 inode，
	// 文件级监听随之静默失效；目录监听 + 文件名过滤在所有平台都稳定
	if err := s.watcher.Add(filepath.Dir(s.filename)); nil != err {
		// 失败关停：Close 关闭事件通道、事件 goroutine 随之退出（Add
		// 失败不残留监听资源）
		_ = s.watcher.Close()
		return err
	}

	slog.Info("file watch server starting...")
	return nil
}

func (s *server) Shutdown(_ context.Context) error {
	return s.watcher.Close()
}
