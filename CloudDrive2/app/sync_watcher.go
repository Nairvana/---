package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// LocalWatcher 文件监控器
type LocalWatcher struct {
	watcher    *fsnotify.Watcher
	manager    *SyncManager
	debounce   map[string]*time.Timer
	debounceMu sync.Mutex
	excludeExt map[string]bool
	rootPath   string
	stopChan   chan struct{}
}

// NewLocalWatcher 创建监控器
func NewLocalWatcher(manager *SyncManager) (*LocalWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &LocalWatcher{
		watcher:  w,
		manager:  manager,
		debounce: make(map[string]*time.Timer),
		excludeExt: map[string]bool{
			".tmp":  true,
			".swp":  true,
			".bak":  true,
			".~":    true,
			".part": true,
		},
		stopChan: make(chan struct{}),
	}, nil
}

// Start 开始监控
func (lw *LocalWatcher) Start(rootPath string) error {
	lw.rootPath = rootPath
	// 递归添加所有子目录
	err := filepath.Walk(rootPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			// 忽略隐藏目录
			base := filepath.Base(path)
			if strings.HasPrefix(base, ".") && base != "." {
				return filepath.SkipDir
			}
			// 忽略 .clouddrive 目录
			if base == ".clouddrive" {
				return filepath.SkipDir
			}
			return lw.watcher.Add(path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	go lw.watchLoop()
	return nil
}

// Stop 停止监控
func (lw *LocalWatcher) Stop() error {
	close(lw.stopChan)
	// 清除所有防抖定时器
	lw.debounceMu.Lock()
	for _, timer := range lw.debounce {
		timer.Stop()
	}
	lw.debounceMu.Unlock()
	return lw.watcher.Close()
}

// AddWatch 添加子目录监控
func (lw *LocalWatcher) AddWatch(path string) error {
	return lw.watcher.Add(path)
}

func (lw *LocalWatcher) watchLoop() {
	for {
		select {
		case <-lw.stopChan:
			return
		case event, ok := <-lw.watcher.Events:
			if !ok {
				return
			}
			lw.handleEvent(event)
		case err, ok := <-lw.watcher.Errors:
			if !ok {
				return
			}
			fmt.Printf("[Watcher] 错误: %v\n", err)
		}
	}
}

func (lw *LocalWatcher) handleEvent(event fsnotify.Event) {
	// 忽略特定路径
	if lw.shouldIgnore(event.Name) {
		return
	}

	// 防抖处理
	lw.debounceMu.Lock()
	if timer, exists := lw.debounce[event.Name]; exists {
		timer.Stop()
	}
	lw.debounce[event.Name] = time.AfterFunc(500*time.Millisecond, func() {
		lw.debounceMu.Lock()
		delete(lw.debounce, event.Name)
		lw.debounceMu.Unlock()
		lw.processEvent(event)
	})
	lw.debounceMu.Unlock()
}

func (lw *LocalWatcher) processEvent(event fsnotify.Event) {
	// 获取文件信息
	fmt.Printf("[Watcher] 收到事件: %s, Op: %v\n", event.Name, event.Op)
	info, err := os.Stat(event.Name)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Printf("[Watcher] 文件已删除: %s\n", event.Name)
			lw.manager.HandleDelete(event.Name)
		}
		return
	}

	// 处理不同事件类型
	switch {
	case event.Op&fsnotify.Create == fsnotify.Create:
		if info.IsDir() {
			// 新目录：添加到监控
			if err := lw.watcher.Add(event.Name); err != nil {
				fmt.Printf("[Watcher] 添加目录监控失败: %v\n", err)
			}
		} else {
			lw.manager.HandleCreate(event.Name, info)
		}
	case event.Op&fsnotify.Write == fsnotify.Write:
		if !info.IsDir() {
			lw.manager.HandleModify(event.Name, info)
		}
	case event.Op&fsnotify.Remove == fsnotify.Remove:
		lw.manager.HandleDelete(event.Name)
	case event.Op&fsnotify.Rename == fsnotify.Rename:
		// Rename 事件不包含新路径，需要配合 Create 事件处理
		// 这里先标记删除，后续 Create 事件会触发上传
		lw.manager.HandleDelete(event.Name)
	case event.Op&fsnotify.Chmod == fsnotify.Chmod:
		// 权限变更忽略
	}
}

func (lw *LocalWatcher) shouldIgnore(path string) bool {
	name := filepath.Base(path)
	// 忽略隐藏文件
	if strings.HasPrefix(name, ".") {
		return true
	}
	// 忽略系统临时文件
	if strings.HasPrefix(name, "~$") {
		return true
	}
	// 忽略 .clouddrive 目录
	if name == ".clouddrive" {
		return true
	}
	// 忽略临时扩展名
	ext := strings.ToLower(filepath.Ext(path))
	return lw.excludeExt[ext]
}

// SetClient 更新客户端（用于 Token 刷新后同步）
func (dm *DirectoryMonitor) SetClient(client *CloudClient) {
	dm.client = client
}
