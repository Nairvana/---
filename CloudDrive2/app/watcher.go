package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ==================== 目录实时监控 ====================

// DirectoryMonitor 目录监控器
type DirectoryMonitor struct {
	client        *CloudClient
	ctx           context.Context
	watchedDirs   map[string]*DirWatchInfo
	watchMutex    sync.RWMutex
	checkInterval time.Duration
	ticker        *time.Ticker
	stopChan      chan struct{}
}

// WatchDirectory 开始监控指定目录
func (dm *DirectoryMonitor) WatchDirectory(docid string, name string) {
	dm.watchMutex.Lock()
	defer dm.watchMutex.Unlock()
	if _, exists := dm.watchedDirs[docid]; exists {
		fmt.Printf("[DirectoryMonitor] 目录 %s 已在监控中\n", name)
		return
	}
	info := &DirWatchInfo{
		DocID:      docid,
		Name:       name,
		LastCheck:  time.Now(),
		FileHashes: make(map[string]string),
		ItemCount:  0,
	}
	dm.watchedDirs[docid] = info
	fmt.Printf("[DirectoryMonitor] 开始监控目录 %s (%s)\n", name, docid)
	go dm.checkSingleDirectory(info)
}

// UnwatchDirectory 停止监控指定目录
func (dm *DirectoryMonitor) UnwatchDirectory(docid string) {
	dm.watchMutex.Lock()
	defer dm.watchMutex.Unlock()
	if info, exists := dm.watchedDirs[docid]; exists {
		delete(dm.watchedDirs, docid)
		fmt.Printf("[DirectoryMonitor] 停止监控目录: %s\n", info.Name)
	}
}

// GetWatchedDirectories 获取正在监控的目录列表
func (dm *DirectoryMonitor) GetWatchedDirectories() []map[string]interface{} {
	dm.watchMutex.RLock()
	defer dm.watchMutex.RUnlock()
	dirs := make([]map[string]interface{}, 0, len(dm.watchedDirs))
	for _, info := range dm.watchedDirs {
		dirs = append(dirs, map[string]interface{}{
			"docid":     info.DocID,
			"name":      info.Name,
			"lastCheck": info.LastCheck.Format("2006-01-02 15:04:05"),
			"itemCount": info.ItemCount,
		})
	}
	return dirs
}

// DirWatchInfo 目录监控信息
type DirWatchInfo struct {
	DocID      string
	Name       string
	LastCheck  time.Time
	FileHashes map[string]string
	ItemCount  int
}

// NewDirectoryMonitor 创建目录监控器
func NewDirectoryMonitor(client *CloudClient, ctx context.Context) *DirectoryMonitor {
	dm := &DirectoryMonitor{
		client:        client,
		ctx:           ctx,
		watchedDirs:   make(map[string]*DirWatchInfo),
		checkInterval: 10 * time.Second,
		stopChan:      make(chan struct{}),
	}
	go dm.monitorLoop()
	fmt.Printf("[DirectoryMonitor] 监控器已启动，检查间隔 %v\n", dm.checkInterval)
	return dm
}

// monitorLoop 监控循环
func (dm *DirectoryMonitor) monitorLoop() {
	dm.ticker = time.NewTicker(dm.checkInterval)
	defer dm.ticker.Stop()
	for {
		select {
		case <-dm.ctx.Done():
			fmt.Println("[DirectoryMonitor] 收到停止信号，退出监控")
			return
		case <-dm.ticker.C:
			dm.checkAllDirectories()
		}
	}
}

// checkAllDirectories 检查所有被监控的目录
func (dm *DirectoryMonitor) checkAllDirectories() {
	dm.watchMutex.RLock()
	dirs := make([]*DirWatchInfo, 0, len(dm.watchedDirs))
	for _, info := range dm.watchedDirs {
		dirs = append(dirs, info)
	}
	dm.watchMutex.RUnlock()
	if len(dirs) == 0 {
		return
	}
	fmt.Printf("[DirectoryMonitor] 检查 %d 个目录...\n", len(dirs))
	for _, dirInfo := range dirs {
		dm.checkSingleDirectory(dirInfo)
	}
}

// checkSingleDirectory 检查单个目录是否有变化
func (dm *DirectoryMonitor) checkSingleDirectory(dirInfo *DirWatchInfo) {
	result, err := dm.client.GetFileList(dirInfo.DocID)
	if err != nil {
		fmt.Printf("[DirectoryMonitor] 获取目录 %s 失败: %v\n", dirInfo.Name, err)
		return
	}
	currentHashes := make(map[string]string)
	currentCount := 0
	if dirs, ok := result["dirs"].([]interface{}); ok {
		currentCount += len(dirs)
	}
	if files, ok := result["files"].([]interface{}); ok {
		currentCount += len(files)
		for _, f := range files {
			if fileMap, ok := f.(map[string]interface{}); ok {
				if name, ok := fileMap["name"].(string); ok {
					if md5, ok := fileMap["md5"].(string); ok {
						currentHashes[name] = md5
					}
				}
			}
		}
	}
	hasChanges := false
	changeType := ""
	if currentCount != dirInfo.ItemCount {
		hasChanges = true
		if currentCount > dirInfo.ItemCount {
			changeType = "新增"
		} else {
			changeType = "删除"
		}
	}
	if !hasChanges && len(currentHashes) > 0 {
		for name, hash := range currentHashes {
			if oldHash, exists := dirInfo.FileHashes[name]; exists {
				if oldHash != hash {
					hasChanges = true
					changeType = "修改"
					break
				}
			} else {
				hasChanges = true
				changeType = "新增"
				break
			}
		}
		if !hasChanges {
			for name := range dirInfo.FileHashes {
				if _, exists := currentHashes[name]; !exists {
					hasChanges = true
					changeType = "删除"
					break
				}
			}
		}
	}
	if hasChanges {
		fmt.Printf("[DirectoryMonitor] 检测到目录 [%s] %s文件\n", dirInfo.Name, changeType)
		eventData := map[string]interface{}{
			"docid":     dirInfo.DocID,
			"name":      dirInfo.Name,
			"change":    changeType,
			"timestamp": time.Now().Unix(),
		}
		runtime.EventsEmit(dm.ctx, "directory:changed", eventData)
		dm.watchMutex.Lock()
		dirInfo.LastCheck = time.Now()
		dirInfo.FileHashes = currentHashes
		dirInfo.ItemCount = currentCount
		dm.watchMutex.Unlock()
	}
}
