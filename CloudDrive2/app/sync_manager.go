package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ---------- CloudAPI 接口 ----------
type CloudAPI interface {
	GetFileList(docid string) (map[string]interface{}, error)
	DeleteFile(docid string) error
	GetFileMetadata(docid string) (*FileMetadata, error)
}

// ---------- SyncManager ----------

type SyncManager struct {
	ctx               context.Context
	cloudAPI          CloudAPI
	uploadMgr         *UploadManager
	downloadMgr       *DownloadManager
	rootDocID         string
	cloudPollInterval time.Duration
	cloudPollTicker   *time.Ticker
	cloudPollStop     chan struct{}
	excludeRules      []string // 当前生效的排除规则
	excludeMu         sync.RWMutex

	config *SyncConfig
	db     interface {
		Get(string) (*SyncRecord, error)
		Set(*SyncRecord) error
		Delete(string) error
		GetAll() ([]*SyncRecord, error)
		Close() error
	}
	watcher interface {
		Start(string) error
		Stop() error
	}
	emitter *StatusEmitter // 来自 sync_status.go

	taskChan chan *SyncTask
	stopChan chan struct{}
	wg       sync.WaitGroup
	mu       sync.RWMutex
}

func NewSyncManager(
	ctx context.Context,
	cloudAPI CloudAPI,
	uploadMgr *UploadManager,
	downloadMgr *DownloadManager,
	rootDocID string,
) *SyncManager {
	return &SyncManager{
		ctx:         ctx,
		cloudAPI:    cloudAPI,
		uploadMgr:   uploadMgr,
		downloadMgr: downloadMgr,
		rootDocID:   rootDocID,
		taskChan:    make(chan *SyncTask, 5000),
		stopChan:    make(chan struct{}),
		emitter:     NewStatusEmitter(ctx), // sync_status.go 中的函数
	}
}

// UpdateClient 更新云盘客户端（用于 Token 刷新后同步）
func (sm *SyncManager) UpdateClient(client *CloudClient) {
	sm.cloudAPI = client
	fmt.Println("[Sync] 云盘客户端已更新")
}

// Start 启动同步
func (sm *SyncManager) Start(config *SyncConfig) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	fmt.Println("[Sync] Start 被调用，配置:", config.RootPath)
	sm.config = config

	if err := os.MkdirAll(config.RootPath, 0755); err != nil {
		return fmt.Errorf("创建同步目录失败: %v", err)
	}
	fmt.Println("[Sync] 同步目录已创建")

	// 初始化状态数据库
	db, err := NewSyncStateDB(config.RootPath)
	if err != nil {
		return fmt.Errorf("初始化状态数据库失败: %v", err)
	}
	sm.db = db
	fmt.Println("[Sync] 状态数据库已初始化")

	sm.emitter.Update(func(s *SyncStatus) {
		s.IsRunning = true
		s.TotalFiles = 0
		s.SyncedFiles = 0
	})
	sm.emitter.Emit() // 立即推送

	// 启动云端轮询（默认10秒）
	sm.cloudPollInterval = 10 * time.Second
	sm.cloudPollStop = make(chan struct{})
	sm.cloudPollTicker = time.NewTicker(sm.cloudPollInterval)
	go sm.cloudPollLoop()

	// 启动文件监控
	watcher, err := NewLocalWatcher(sm)
	if err != nil {
		return err
	}
	sm.watcher = watcher
	if err := watcher.Start(config.RootPath); err != nil {
		return err
	}
	fmt.Println("[Sync] 文件监控已启动")

	// 从配置加载排除规则
	configData, _ := sm.loadExcludeRulesFromConfig()
	sm.UpdateExcludeRules(configData)

	sm.emitter.Update(func(s *SyncStatus) {
		s.IsRunning = true
		s.TotalFiles = 0
		s.SyncedFiles = 0
	})

	sm.wg.Add(1)
	go sm.processTasks()
	go sm.initialSync()

	fmt.Printf("[Sync] 同步已启动，根目录: %s\n", config.RootPath)
	return nil
}

func (sm *SyncManager) cloudPollLoop() {
	for {
		select {
		case <-sm.cloudPollStop:
			return
		case <-sm.cloudPollTicker.C:
			sm.pollCloudChanges()
		}
	}
}

func (sm *SyncManager) pollCloudChanges() {
	fmt.Println("[Sync] 云端轮询检查...")

	// 1. 获取云端所有文件（递归）
	cloudFiles, err := sm.fetchCloudFiles(sm.rootDocID)
	if err != nil {
		fmt.Printf("[Sync] 云端轮询失败: %v\n", err)
		return
	}
	fmt.Printf("[Sync] 云端文件数: %d\n", len(cloudFiles))

	// 2. 获取本地所有同步记录
	localRecords, err := sm.db.GetAll()
	if err != nil {
		fmt.Printf("[Sync] 获取本地记录失败: %v\n", err)
		return
	}
	fmt.Printf("[Sync] 本地记录数: %d\n", len(localRecords))

	// 3. 构建云端路径映射
	cloudMap := make(map[string]string) // relPath -> docid
	for _, f := range cloudFiles {
		relPath := filepath.ToSlash(f.RelPath)
		cloudMap[relPath] = f.DocID
	}

	// 4. 构建本地路径映射（实际存在的文件）
	localExistingMap := make(map[string]bool)
	for _, record := range localRecords {
		relPath, err := filepath.Rel(sm.config.RootPath, record.LocalPath)
		if err != nil {
			continue
		}
		relPath = filepath.ToSlash(relPath)
		// 检查本地文件是否真实存在
		if _, err := os.Stat(record.LocalPath); err == nil {
			localExistingMap[relPath] = true
		} else {
			fmt.Printf("[Sync] 本地记录文件不存在: %s\n", record.LocalPath)
		}
	}

	// 5. 检查云端新增：云端有但本地没有（或本地文件不存在）
	for relPath, docid := range cloudMap {
		if !localExistingMap[relPath] {
			// 检查是否被排除，如果是则跳过
			if sm.isExcluded(relPath) {
				fmt.Printf("[Sync] 云端新增文件被排除规则命中，跳过下载: %s\n", relPath)
				continue
			}
			// 本地没有该文件，需要下载
			localPath := filepath.Join(sm.config.RootPath, relPath)
			fmt.Printf("[Sync] 云端新增文件: %s, docid=%s, 下载到本地\n", relPath, docid)
			sm.enqueueTask(&SyncTask{
				Type:       "download",
				CloudDocID: docid,
				LocalPath:  localPath,
				Priority:   1,
			})
		} else {
			// 文件存在，可进一步检查 MD5 变化（暂不实现）
		}
	}

	// 6. 检查云端删除：本地有但云端无
	for _, record := range localRecords {
		// 跳过 excluded 状态的记录
		if record.Status == "excluded" {
			continue
		}
		relPath, err := filepath.Rel(sm.config.RootPath, record.LocalPath)
		if err != nil {
			continue
		}
		relPath = filepath.ToSlash(relPath)

		if _, exists := cloudMap[relPath]; !exists {
			if record.CloudDocID != "" {
				fmt.Printf("[Sync] 云端已删除文件: %s (docid=%s)，入队删除任务\n", relPath, record.CloudDocID)
				sm.enqueueTask(&SyncTask{
					Type:       "delete",
					LocalPath:  record.LocalPath,
					CloudDocID: record.CloudDocID,
					Priority:   1,
				})
			} else {
				// 云端不存在，且本地记录没有 docid，直接清理残留记录和本地文件
				fmt.Printf("[Sync] 本地记录无 CloudDocID，云端也不存在，删除本地残留: %s\n", relPath)
				sm.db.Delete(record.LocalPath)
				if _, err := os.Stat(record.LocalPath); err == nil {
					os.Remove(record.LocalPath)
				}
			}
		}
	}
}

// Stop 停止同步
func (sm *SyncManager) Stop() error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	close(sm.stopChan)
	sm.wg.Wait()

	if sm.watcher != nil {
		sm.watcher.Stop()
	}
	if sm.db != nil {
		sm.db.Close()
	}
	if sm.cloudPollTicker != nil {
		sm.cloudPollTicker.Stop()
	}
	if sm.cloudPollStop != nil {
		close(sm.cloudPollStop)
	}

	sm.emitter.Update(func(s *SyncStatus) {
		s.IsRunning = false
	})
	fmt.Println("[Sync] 同步已停止")
	sm.emitter.Emit()

	return nil
}

// GetStatus 获取当前状态
func (sm *SyncManager) GetStatus() *SyncStatus {
	return sm.emitter.Get()
}

// ========== 事件处理器（被 watcher 调用） ==========

func (sm *SyncManager) HandleCreate(path string, info os.FileInfo) {
	fmt.Printf("[Sync] HandleCreate 被调用: %s\n", path)
	relPath, _ := filepath.Rel(sm.config.RootPath, path)
	relPath = filepath.ToSlash(relPath)
	if sm.isExcluded(relPath) {
		fmt.Printf("[Sync] 排除规则命中: %s\n", relPath)
		// 创建排除记录，防止后续轮询误删
		md5Hash, _ := calculateFileMD5(path)
		record := &SyncRecord{
			LocalPath:  path,
			LocalMD5:   md5Hash,
			IsDir:      info.IsDir(),
			Status:     "excluded",
			LastSync:   time.Now(),
			Size:       info.Size(),
			ModifiedAt: info.ModTime(),
			CloudDocID: "",
		}
		if sm.db != nil {
			sm.db.Set(record)
		}
		return
	}
	if sm.config.SyncMode == "download-only" {
		return
	}
	if sm.db != nil {
		record, _ := sm.db.Get(path)
		if record != nil && record.Status == "synced" {
			md5Hash, _ := calculateFileMD5(path)
			if record.LocalMD5 == md5Hash {
				return
			}
		}
	}
	_, _ = filepath.Rel(sm.config.RootPath, path)
	sm.enqueueTask(&SyncTask{
		Type:        "upload",
		LocalPath:   path,
		ParentDocID: sm.rootDocID,
		Priority:    0,
	})
}

func (sm *SyncManager) HandleModify(path string, info os.FileInfo) {
	fmt.Printf("[Sync] HandleModify 被调用: %s\n", path)
	relPath, _ := filepath.Rel(sm.config.RootPath, path)
	relPath = filepath.ToSlash(relPath)
	if sm.isExcluded(relPath) {
		fmt.Printf("[Sync] 排除规则命中: %s\n", relPath)
		// 更新排除记录
		md5Hash, _ := calculateFileMD5(path)
		record := &SyncRecord{
			LocalPath:  path,
			LocalMD5:   md5Hash,
			IsDir:      info.IsDir(),
			Status:     "excluded",
			LastSync:   time.Now(),
			Size:       info.Size(),
			ModifiedAt: info.ModTime(),
			CloudDocID: "",
		}
		if sm.db != nil {
			sm.db.Set(record)
		}
		return
	}
	if sm.config.SyncMode == "download-only" {
		return
	}
	newMD5, err := calculateFileMD5(path)
	if err != nil {
		return
	}
	if sm.db != nil {
		record, _ := sm.db.Get(path)
		if record != nil && record.LocalMD5 == newMD5 {
			return
		}
	}
	_, _ = filepath.Rel(sm.config.RootPath, path)
	sm.enqueueTask(&SyncTask{
		Type:        "upload",
		LocalPath:   path,
		ParentDocID: sm.rootDocID,
		Priority:    0,
	})
}

func (sm *SyncManager) HandleDelete(path string) {
	if sm.config == nil || sm.config.SyncMode == "download-only" {
		return
	}

	fmt.Printf("[Sync] HandleDelete 被调用: %s\n", path)
	relPath, _ := filepath.Rel(sm.config.RootPath, path)
	relPath = filepath.ToSlash(relPath)
	if sm.isExcluded(relPath) {
		fmt.Printf("[Sync] 排除规则命中: %s\n", relPath)
		return
	}

	// 从数据库获取记录
	record, err := sm.db.Get(path)
	if err != nil {
		fmt.Printf("[Sync] 读取数据库记录失败: %v\n", err)
	}

	if record != nil && record.CloudDocID != "" {
		// 有记录，直接删除
		fmt.Printf("[Sync] 从数据库找到记录，docid=%s\n", record.CloudDocID)
		sm.enqueueTask(&SyncTask{
			Type:       "delete",
			LocalPath:  path,
			CloudDocID: record.CloudDocID,
			Priority:   0,
		})
		return
	}

	// 没有记录，尝试通过文件名在云端查找
	fileName := filepath.Base(path)
	fmt.Printf("[Sync] 本地无记录，尝试云端查找: %s\n", fileName)

	// 获取当前目录的云端文件列表
	// 注意：这里简化处理，只查根目录。实际应查父目录
	cloudFiles, err := sm.fetchCloudFiles(sm.rootDocID)
	if err != nil {
		fmt.Printf("[Sync] 获取云端列表失败: %v\n", err)
		return
	}

	for _, f := range cloudFiles {
		if f.RelPath == fileName {
			fmt.Printf("[Sync] 云端找到匹配文件: %s, docid=%s\n", fileName, f.DocID)
			sm.enqueueTask(&SyncTask{
				Type:       "delete",
				LocalPath:  path,
				CloudDocID: f.DocID,
				Priority:   0,
			})
			return
		}
	}

	fmt.Printf("[Sync] 未在云端找到 %s，跳过删除\n", fileName)
}

// ========== 初始同步 ==========

func (sm *SyncManager) initialSync() {
	fmt.Println("[Sync] 开始初始全量同步...")

	cloudFiles, err := sm.fetchCloudFiles(sm.rootDocID)
	if err != nil {
		fmt.Printf("[Sync] 获取云端文件列表失败: %v\n", err)
		return
	}

	localFiles, err := sm.scanLocalFiles(sm.config.RootPath)
	if err != nil {
		fmt.Printf("[Sync] 扫描本地文件失败: %v\n", err)
		return
	}

	cloudMap := make(map[string]string)
	for _, f := range cloudFiles {
		cloudMap[f.RelPath] = f.DocID
	}

	localMap := make(map[string]string)
	for _, f := range localFiles {
		localMap[f.RelPath] = f.MD5
	}

	total := len(localMap) + len(cloudMap)
	sm.emitter.Update(func(s *SyncStatus) {
		s.TotalFiles = total
		s.SyncedFiles = 0
	})

	taskCount := 0
	for relPath, md5 := range localMap {
		// 检查是否被排除
		if sm.isExcluded(relPath) {
			fmt.Printf("[Sync] 初始同步排除: %s\n", relPath)
			// 创建排除记录
			localPath := filepath.Join(sm.config.RootPath, relPath)
			info, _ := os.Stat(localPath)
			record := &SyncRecord{
				LocalPath: localPath,
				LocalMD5:  md5,
				IsDir:     info != nil && info.IsDir(),
				Status:    "excluded",
				LastSync:  time.Now(),
				Size: func() int64 {
					if info != nil {
						return info.Size()
					}
					return 0
				}(),
				CloudDocID: "",
			}
			if sm.db != nil {
				sm.db.Set(record)
			}
			continue
		}
		if _, exists := cloudMap[relPath]; !exists {
			sm.enqueueTask(&SyncTask{
				Type:        "upload",
				LocalPath:   filepath.Join(sm.config.RootPath, relPath),
				ParentDocID: sm.rootDocID,
				Priority:    1,
			})
			taskCount++
		}
	}

	for relPath, docid := range cloudMap {
		if _, exists := localMap[relPath]; !exists {
			// 检查云端文件是否被排除（如果路径匹配排除规则）
			if sm.isExcluded(relPath) {
				fmt.Printf("[Sync] 云端文件被排除规则命中，跳过下载: %s\n", relPath)
				continue
			}
			sm.enqueueTask(&SyncTask{
				Type:        "download",
				LocalPath:   filepath.Join(sm.config.RootPath, relPath),
				CloudDocID:  docid,
				ParentDocID: sm.rootDocID,
				Priority:    1,
			})
			taskCount++
		}
	}

	fmt.Printf("[Sync] 初始同步: 生成 %d 个任务\n", taskCount)
	sm.emitter.Emit()
}

// ========== 任务处理循环 ==========

func (sm *SyncManager) processTasks() {
	defer sm.wg.Done()
	for {
		select {
		case <-sm.stopChan:
			return
		case task := <-sm.taskChan:
			sm.executeTask(task)
		}
	}
}

func (sm *SyncManager) executeTask(task *SyncTask) {
	switch task.Type {
	case "upload":
		sm.executeUpload(task)
	case "download":
		sm.executeDownload(task)
	case "delete":
		sm.executeDelete(task)
	}
}

func (sm *SyncManager) executeUpload(task *SyncTask) {
	fmt.Printf("[Sync] 上传: %s\n", filepath.Base(task.LocalPath))

	sm.emitter.Update(func(s *SyncStatus) {
		s.CurrentFile = filepath.Base(task.LocalPath)
		s.Uploading++
	})

	taskID := sm.uploadMgr.AddUploadTask(task.LocalPath, task.ParentDocID)
	if taskID == "" {
		sm.handleError(task, "上传任务添加失败")
		return
	}

	md5Hash, _ := calculateFileMD5(task.LocalPath)
	info, _ := os.Stat(task.LocalPath)
	record := &SyncRecord{
		LocalPath:  task.LocalPath,
		LocalMD5:   md5Hash,
		IsDir:      false,
		Status:     "synced",
		LastSync:   time.Now(),
		Size:       info.Size(),
		ModifiedAt: info.ModTime(),
	}
	if sm.db != nil {
		sm.db.Set(record)
	}

	sm.emitter.Update(func(s *SyncStatus) {
		s.Uploading--
		s.SyncedFiles++
		s.CurrentFile = ""
	})

	sm.emitter.Emit()

}

func (sm *SyncManager) executeDownload(task *SyncTask) {
	fmt.Printf("[Sync] 下载: %s\n", filepath.Base(task.LocalPath))

	sm.emitter.Update(func(s *SyncStatus) {
		s.CurrentFile = filepath.Base(task.LocalPath)
		s.Downloading++
	})

	metadata, err := sm.cloudAPI.GetFileMetadata(task.CloudDocID)
	if err != nil {
		sm.handleError(task, "获取元数据失败: "+err.Error())
		return
	}

	if err := os.MkdirAll(filepath.Dir(task.LocalPath), 0755); err != nil {
		sm.handleError(task, "创建目录失败: "+err.Error())
		return
	}

	taskID := sm.downloadMgr.AddDownloadTask(
		task.CloudDocID,
		metadata.Rev,
		metadata.Name,
		metadata.Size,
		task.LocalPath,
	)
	if taskID == "" {
		sm.handleError(task, "下载任务添加失败")
		return
	}

	md5Val, _ := calculateFileMD5(task.LocalPath)
	record := &SyncRecord{
		LocalPath:  task.LocalPath,
		CloudDocID: task.CloudDocID,
		CloudRev:   metadata.Rev,
		LocalMD5:   md5Val,
		Status:     "synced",
		LastSync:   time.Now(),
		Size:       metadata.Size,
		IsDir:      false,
	}
	if sm.db != nil {
		sm.db.Set(record)
	}

	sm.emitter.Update(func(s *SyncStatus) {
		s.Downloading--
		s.SyncedFiles++
		s.CurrentFile = ""
	})

	sm.emitter.Emit()

}

func (sm *SyncManager) executeDelete(task *SyncTask) {
	fmt.Printf("[Sync] 删除: %s\n", filepath.Base(task.LocalPath))

	sm.emitter.Update(func(s *SyncStatus) {
		s.CurrentFile = filepath.Base(task.LocalPath)
	})

	err := sm.cloudAPI.DeleteFile(task.CloudDocID)
	if err != nil {
		sm.handleError(task, "删除失败: "+err.Error())
		return
	}

	if sm.db != nil {
		sm.db.Delete(task.LocalPath)
	}

	sm.emitter.Update(func(s *SyncStatus) {
		s.SyncedFiles++
		s.CurrentFile = ""
	})

	sm.emitter.Emit()

}

// ========== 辅助方法 ==========

func (sm *SyncManager) enqueueTask(task *SyncTask) {
	sm.taskChan <- task // 阻塞直到有空间
}

func (sm *SyncManager) handleError(task *SyncTask, errMsg string) {
	fmt.Printf("[Sync] 错误: %s - %s\n", task.LocalPath, errMsg)
	sm.emitter.Update(func(s *SyncStatus) {
		s.CurrentFile = ""
	})
}

// ========== 文件扫描 ==========

func (sm *SyncManager) fetchCloudFiles(docid string) ([]FileInfo, error) {
	var result []FileInfo
	list, err := sm.cloudAPI.GetFileList(docid)
	if err != nil {
		return nil, err
	}

	if files, ok := list["files"].([]interface{}); ok {
		for _, f := range files {
			if fileMap, ok := f.(map[string]interface{}); ok {
				info := FileInfo{
					RelPath: fileMap["name"].(string),
					DocID:   fileMap["docid"].(string),
				}
				if md5, ok := fileMap["md5"].(string); ok {
					info.MD5 = md5
				}
				if size, ok := fileMap["size"].(float64); ok {
					info.Size = int64(size)
				}
				result = append(result, info)
			}
		}
	}

	if dirs, ok := list["dirs"].([]interface{}); ok {
		for _, d := range dirs {
			if dirMap, ok := d.(map[string]interface{}); ok {
				subDocID, _ := dirMap["docid"].(string)
				subName, _ := dirMap["name"].(string)
				if subDocID == "" {
					continue
				}
				subFiles, err := sm.fetchCloudFiles(subDocID)
				if err != nil {
					fmt.Printf("[Sync] 获取子目录 %s 失败: %v\n", subName, err)
					continue
				}
				for _, sf := range subFiles {
					sf.RelPath = filepath.Join(subName, sf.RelPath)
					result = append(result, sf)
				}
			}
		}
	}
	return result, nil
}

func (sm *SyncManager) scanLocalFiles(root string) ([]FileInfo, error) {
	var result []FileInfo
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		base := filepath.Base(path)
		if info.IsDir() && (strings.HasPrefix(base, ".") || base == ".clouddrive") {
			return filepath.SkipDir
		}
		if info.IsDir() {
			return nil
		}
		relPath, _ := filepath.Rel(root, path)
		md5, _ := calculateFileMD5(path)
		result = append(result, FileInfo{
			RelPath: relPath,
			MD5:     md5,
			Size:    info.Size(),
			IsDir:   false,
		})
		return nil
	})
	return result, err
}

// UpdateExcludeRules 更新排除规则（由 App 调用）
func (sm *SyncManager) UpdateExcludeRules(rules []string) {
	sm.excludeMu.Lock()
	defer sm.excludeMu.Unlock()
	sm.excludeRules = rules
	fmt.Printf("[Sync] 排除规则已更新: %v\n", rules)
}

// isExcluded 检查相对路径是否被排除
func (sm *SyncManager) isExcluded(relPath string) bool {
	fmt.Printf("[Sync] isExcluded 检查: %s, 规则: %v\n", relPath, sm.excludeRules)
	parts := strings.Split(relPath, "/")
	for _, p := range parts {
		if len(p) > 0 && p[0] == '.' {
			if p == "." || p == ".." {
				continue
			}
			return true
		}
	}

	// 2. 用户自定义规则
	sm.excludeMu.RLock()
	defer sm.excludeMu.RUnlock()
	for _, rule := range sm.excludeRules {
		// 如果规则包含通配符，使用 filepath.Match
		if strings.ContainsAny(rule, "*?[]") {
			matched, err := filepath.Match(rule, relPath)
			if err == nil && matched {
				return true
			}
			// 如果规则以 /* 结尾，尝试前缀匹配（例如 cache/*）
			if strings.HasSuffix(rule, "/*") {
				prefix := strings.TrimSuffix(rule, "/*")
				if strings.HasPrefix(relPath, prefix+"/") {
					return true
				}
			}
		} else {
			// 纯文件夹名（无通配符）：匹配前缀（路径以 rule/ 开头，或恰好等于 rule）
			if relPath == rule || strings.HasPrefix(relPath, rule+"/") {
				return true
			}
		}
	}
	return false
}

// loadExcludeRulesFromConfig 从配置文件加载排除规则（仅内部使用）
func (sm *SyncManager) loadExcludeRulesFromConfig() ([]string, error) {
	data, err := os.ReadFile("config.json")
	if err != nil {
		return []string{}, nil
	}
	var config struct {
		ExcludeFolders []string `json:"exclude_folders"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return []string{}, nil
	}
	return config.ExcludeFolders, nil
}
