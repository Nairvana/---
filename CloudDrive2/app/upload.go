package app

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ==================== 上传任务管理（生产者-消费者模型） ====================

// UploadTask 上传任务
type UploadTask struct {
	ID          string
	FilePath    string
	FileName    string
	FileSize    int64
	FileHash    string
	CRC32       string
	ParentDocID string
	Status      string // waiting, processing, preupload, uploading, confirming, completed, error, cancelled
	Progress    int
	Error       string
	CreatedAt   time.Time
	ctx         context.Context
	cancel      context.CancelFunc
}

// UploadProgress 上传进度事件
type UploadProgress struct {
	TaskID   string `json:"taskId"`
	FileName string `json:"fileName"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Error    string `json:"error,omitempty"`
}

// UploadManager 上传管理器
type UploadManager struct {
	client         *CloudClient
	ctx            context.Context
	taskChan       chan *UploadTask
	tasks          map[string]*UploadTask
	tasksMutex     sync.RWMutex
	maxConcurrent  int
	workerCount    int
	activeTasks    int
	activeMutex    sync.Mutex
	totalFiles     int64
	completedFiles int64
	totalBytes     int64
	uploadedBytes  int64
	statsMutex     sync.Mutex
	wg             sync.WaitGroup
}

// AddUploadTask 添加上传任务
func (um *UploadManager) AddUploadTask(filePath string, parentDocID string) string {
	if um.client == nil {
		return ""
	}
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return ""
	}
	fileHash, err := calculateFileMD5(filePath)
	if err != nil {
		return ""
	}
	crc32Value, err := calculateFileCRC32(filePath)
	if err != nil {
		return ""
	}
	taskID := generateTaskID()
	ctx, cancel := context.WithCancel(um.ctx)
	task := &UploadTask{
		ID:          taskID,
		FilePath:    filePath,
		FileName:    filepath.Base(filePath),
		FileSize:    fileInfo.Size(),
		FileHash:    fileHash,
		CRC32:       crc32Value,
		ParentDocID: parentDocID,
		Status:      "waiting",
		Progress:    0,
		Error:       "",
		CreatedAt:   time.Now(),
		ctx:         ctx,
		cancel:      cancel,
	}
	um.tasksMutex.Lock()
	um.tasks[taskID] = task
	um.totalFiles++
	um.totalBytes += fileInfo.Size()
	um.tasksMutex.Unlock()

	select {
	case um.taskChan <- task:
		fmt.Printf("[UploadManager] 任务已加入队列: %s (队列容量: %d/%d)\n",
			task.FileName, len(um.taskChan), cap(um.taskChan))
		um.emitProgress(taskID, task.FileName, "waiting", 0, "")
	default:
		fmt.Printf("[UploadManager] 任务队列已满，无法添加任务: %s\n", task.FileName)
		um.updateTaskError(taskID, "任务队列已满，请稍后重试")
		um.emitProgress(taskID, task.FileName, "error", 0, "任务队列已满")
	}
	return taskID
}

// CancelUpload 取消上传任务
func (um *UploadManager) CancelUpload(taskID string) bool {
	um.tasksMutex.RLock()
	task, exists := um.tasks[taskID]
	um.tasksMutex.RUnlock()
	if !exists {
		return false
	}
	task.cancel()
	fmt.Printf("[UploadManager] 取消任务: %s\n", task.FileName)
	return true
}

// GetUploadTasks 获取所有上传任务列表
func (um *UploadManager) GetUploadTasks() []map[string]interface{} {
	um.tasksMutex.RLock()
	defer um.tasksMutex.RUnlock()
	tasks := make([]map[string]interface{}, 0, len(um.tasks))
	for _, task := range um.tasks {
		tasks = append(tasks, map[string]interface{}{
			"id":        task.ID,
			"fileName":  task.FileName,
			"fileSize":  task.FileSize,
			"status":    task.Status,
			"progress":  task.Progress,
			"error":     task.Error,
			"createdAt": task.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return tasks
}

// GetUploadStats 获取上传统计信息
func (um *UploadManager) GetUploadStats() map[string]interface{} {
	return um.getUploadStats()
}

// GetActiveTasksCount 获取当前活跃上传任务数
func (um *UploadManager) GetActiveTasksCount() int {
	return um.getUploadStats()["activeTasks"].(int)
}

// NewUploadManager 创建上传管理器
func NewUploadManager(client *CloudClient, ctx context.Context) *UploadManager {
	maxConcurrent := 3
	um := &UploadManager{
		client:        client,
		ctx:           ctx,
		taskChan:      make(chan *UploadTask, 10),
		tasks:         make(map[string]*UploadTask),
		maxConcurrent: maxConcurrent,
		workerCount:   maxConcurrent,
	}
	for i := 0; i < maxConcurrent; i++ {
		um.wg.Add(1)
		go um.worker(i)
		fmt.Printf("[UploadManager] Worker %d 已启动\n", i)
	}
	return um
}

// SetClient 更新客户端
func (um *UploadManager) SetClient(client *CloudClient) {
	um.client = client
}

// worker 工作协程
func (um *UploadManager) worker(id int) {
	defer um.wg.Done()
	fmt.Printf("[UploadWorker-%d] 启动\n", id)
	for task := range um.taskChan {
		select {
		case <-um.ctx.Done():
			fmt.Printf("[UploadWorker-%d] 收到停止信号\n", id)
			return
		case <-task.ctx.Done():
			fmt.Printf("[UploadWorker-%d] 任务 %s 被取消\n", id, task.FileName)
			um.updateTaskStatus(task.ID, "cancelled")
			continue
		default:
			um.activeMutex.Lock()
			um.activeTasks++
			activeCount := um.activeTasks
			um.activeMutex.Unlock()
			fmt.Printf("[UploadWorker-%d] 开始处理任务: %s (当前活跃: %d/%d)\n",
				id, task.FileName, activeCount, um.maxConcurrent)
			um.updateTaskStatus(task.ID, "processing")
			um.processTask(task)
			um.activeMutex.Lock()
			um.activeTasks--
			activeCount = um.activeTasks
			um.activeMutex.Unlock()
			fmt.Printf("[UploadWorker-%d] 完成任务: %s (剩余活跃: %d)\n",
				id, task.FileName, activeCount)
		}
	}
	fmt.Printf("[UploadWorker-%d] 退出\n", id)
}

func (um *UploadManager) updateTaskStatus(taskID, status string) {
	um.tasksMutex.Lock()
	defer um.tasksMutex.Unlock()
	if task, exists := um.tasks[taskID]; exists {
		task.Status = status
	}
}

func (um *UploadManager) updateTaskProgress(taskID string, progress int) {
	um.tasksMutex.Lock()
	defer um.tasksMutex.Unlock()
	if task, exists := um.tasks[taskID]; exists {
		task.Progress = progress
	}
}

func (um *UploadManager) updateTaskError(taskID, errMsg string) {
	um.tasksMutex.Lock()
	defer um.tasksMutex.Unlock()
	if task, exists := um.tasks[taskID]; exists {
		task.Error = errMsg
		task.Status = "error"
	}
}

func (um *UploadManager) addCompletedFile(fileSize int64) {
	um.statsMutex.Lock()
	defer um.statsMutex.Unlock()
	um.completedFiles++
	um.uploadedBytes += fileSize
}

func (um *UploadManager) getUploadStats() map[string]interface{} {
	um.statsMutex.Lock()
	defer um.statsMutex.Unlock()
	um.activeMutex.Lock()
	activeTasks := um.activeTasks
	um.activeMutex.Unlock()
	progress := 0.0
	if um.totalBytes > 0 {
		progress = float64(um.uploadedBytes) / float64(um.totalBytes) * 100
	}
	return map[string]interface{}{
		"totalFiles":     um.totalFiles,
		"completedFiles": um.completedFiles,
		"activeTasks":    activeTasks,
		"totalBytes":     um.totalBytes,
		"uploadedBytes":  um.uploadedBytes,
		"progress":       progress,
	}
}

// processTask 处理单个上传任务
func (um *UploadManager) processTask(task *UploadTask) {
	fmt.Printf("[UploadManager] 开始处理任务: %s\n", task.FileName)

	// 调用 UploadFileData，它内部会处理秒传、S3上传和结束
	um.updateTaskAndEmitProgress(task, "preupload", 5, "")
	uploadResult, err := um.client.UploadFileData(task.ctx, task, func(progress int) {
		// progress 为 0-100 的上传进度
		newProgress := 20 + progress*60/100
		um.updateTaskAndEmitProgress(task, "uploading", newProgress, "")
		// 更新统计中的已上传字节（近似）
		um.statsMutex.Lock()
		oldBytes := float64(task.Progress) * float64(task.FileSize) / 100
		newBytes := float64(newProgress) * float64(task.FileSize) / 100
		um.uploadedBytes += int64(newBytes - oldBytes)
		task.Progress = newProgress
		um.statsMutex.Unlock()
	})
	if err != nil {
		if task.ctx.Err() == context.Canceled {
			um.updateTaskAndEmitProgress(task, "cancelled", 0, "用户取消")
		} else {
			um.updateTaskAndEmitProgress(task, "error", 0, fmt.Sprintf("上传失败: %v", err))
		}
		return
	}
	um.updateTaskAndEmitProgress(task, "completed", 100, "")
	fmt.Printf("[UploadManager] 任务完成: %s, UploadID: %s\n", task.FileName, uploadResult.UploadID)
	um.addCompletedFile(task.FileSize)
}

// updateTaskAndEmitProgress 更新任务状态并发送进度事件
func (um *UploadManager) updateTaskAndEmitProgress(task *UploadTask, status string, progress int, errorMsg string) {
	task.Status = status
	task.Progress = progress
	task.Error = errorMsg
	event := UploadProgress{
		TaskID:   task.ID,
		FileName: task.FileName,
		Status:   status,
		Progress: progress,
		Error:    errorMsg,
	}
	runtime.EventsEmit(um.ctx, "upload:progress", event)
}

// emitProgress 发送进度事件（供外部调用）
func (um *UploadManager) emitProgress(taskID, _ string, status string, progress int, error string) {
	um.tasksMutex.RLock()
	task, exists := um.tasks[taskID]
	um.tasksMutex.RUnlock()
	if !exists {
		return
	}
	um.updateTaskAndEmitProgress(task, status, progress, error)
}
