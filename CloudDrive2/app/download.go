package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ==================== 文件下载管理（生产者-消费者模型） ====================

// DownloadTask 下载任务
type DownloadTask struct {
	ID         string
	DocID      string
	Rev        string
	FileName   string
	FileSize   int64
	SavePath   string
	Status     string // waiting, processing, downloading, completed, error, cancelled
	Progress   int
	Downloaded int64
	Error      string
	CreatedAt  time.Time
	ctx        context.Context
	cancel     context.CancelFunc
}

// DownloadProgress 下载进度事件
type DownloadProgress struct {
	TaskID     string `json:"taskId"`
	FileName   string `json:"fileName"`
	Status     string `json:"status"`
	Progress   int    `json:"progress"`
	Downloaded int64  `json:"downloaded"`
	TotalBytes int64  `json:"totalBytes"`
	Speed      string `json:"speed"`
	Error      string `json:"error,omitempty"`
}

// DownloadManager 下载管理器
type DownloadManager struct {
	client          *CloudClient
	ctx             context.Context
	taskChan        chan *DownloadTask
	tasks           map[string]*DownloadTask
	tasksMutex      sync.RWMutex
	maxConcurrent   int
	workerCount     int
	activeTasks     int
	activeMutex     sync.Mutex
	totalFiles      int64
	completedFiles  int64
	totalBytes      int64
	downloadedBytes int64
	statsMutex      sync.Mutex
	wg              sync.WaitGroup
}

// AddDownloadTask 添加下载任务
func (dm *DownloadManager) AddDownloadTask(docid string, rev string, fileName string, fileSize int64, savePath string) string {
	if dm.client == nil {
		return ""
	}
	taskID := generateTaskID()
	ctx, cancel := context.WithCancel(dm.ctx)
	task := &DownloadTask{
		ID:         taskID,
		DocID:      docid,
		Rev:        rev,
		FileName:   fileName,
		FileSize:   fileSize,
		SavePath:   savePath,
		Status:     "waiting",
		Progress:   0,
		Downloaded: 0,
		Error:      "",
		CreatedAt:  time.Now(),
		ctx:        ctx,
		cancel:     cancel,
	}
	dm.tasksMutex.Lock()
	dm.tasks[taskID] = task
	dm.totalFiles++
	dm.totalBytes += fileSize
	dm.tasksMutex.Unlock()

	select {
	case dm.taskChan <- task:
		fmt.Printf("[DownloadManager] 下载任务已加入队列: %s (队列容量: %d/%d)\n",
			task.FileName, len(dm.taskChan), cap(dm.taskChan))
		dm.emitProgress(taskID, task.FileName, "waiting", 0, 0, fileSize, "", "")
	default:
		fmt.Printf("[DownloadManager] 下载任务队列已满，无法添加任务: %s\n", task.FileName)
		dm.updateTaskError(taskID, "任务队列已满，请稍后重试")
		dm.emitProgress(taskID, task.FileName, "error", 0, 0, fileSize, "", "任务队列已满")
	}
	return taskID
}

// CancelDownload 取消下载任务
func (dm *DownloadManager) CancelDownload(taskID string) bool {
	dm.tasksMutex.RLock()
	task, exists := dm.tasks[taskID]
	dm.tasksMutex.RUnlock()
	if !exists {
		return false
	}
	task.cancel()
	fmt.Printf("[DownloadManager] 取消下载任务: %s\n", task.FileName)
	return true
}

// GetDownloadTasks 获取所有下载任务列表
func (dm *DownloadManager) GetDownloadTasks() []map[string]interface{} {
	dm.tasksMutex.RLock()
	defer dm.tasksMutex.RUnlock()
	tasks := make([]map[string]interface{}, 0, len(dm.tasks))
	for _, task := range dm.tasks {
		tasks = append(tasks, map[string]interface{}{
			"id":         task.ID,
			"fileName":   task.FileName,
			"fileSize":   task.FileSize,
			"status":     task.Status,
			"progress":   task.Progress,
			"downloaded": task.Downloaded,
			"savePath":   task.SavePath,
			"error":      task.Error,
			"createdAt":  task.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return tasks
}

// GetDownloadStats 获取下传统计信息
func (dm *DownloadManager) GetDownloadStats() map[string]interface{} {
	return dm.getDownloadStats()
}

// GetActiveDownloadTasksCount 获取当前活跃下载任务数
func (dm *DownloadManager) GetActiveDownloadTasksCount() int {
	return dm.getDownloadStats()["activeTasks"].(int)
}

// NewDownloadManager 创建下载管理器
func NewDownloadManager(client *CloudClient, ctx context.Context) *DownloadManager {
	maxConcurrent := 3
	dm := &DownloadManager{
		client:        client,
		ctx:           ctx,
		taskChan:      make(chan *DownloadTask, 10),
		tasks:         make(map[string]*DownloadTask),
		maxConcurrent: maxConcurrent,
		workerCount:   maxConcurrent,
	}
	for i := 0; i < maxConcurrent; i++ {
		dm.wg.Add(1)
		go dm.worker(i)
		fmt.Printf("[DownloadManager] Worker %d 已启动\n", i)
	}
	return dm
}

// SetClient 更新客户端
func (dm *DownloadManager) SetClient(client *CloudClient) {
	dm.client = client
}

// worker 工作协程
func (dm *DownloadManager) worker(id int) {
	defer dm.wg.Done()
	fmt.Printf("[DownloadWorker-%d] 启动\n", id)
	for task := range dm.taskChan {
		select {
		case <-dm.ctx.Done():
			fmt.Printf("[DownloadWorker-%d] 收到停止信号\n", id)
			return
		case <-task.ctx.Done():
			fmt.Printf("[DownloadWorker-%d] 任务 %s 被取消\n", id, task.FileName)
			dm.updateTaskStatus(task.ID, "cancelled")
			continue
		default:
			dm.activeMutex.Lock()
			dm.activeTasks++
			activeCount := dm.activeTasks
			dm.activeMutex.Unlock()
			fmt.Printf("[DownloadWorker-%d] 开始处理任务: %s (当前活跃: %d/%d)\n",
				id, task.FileName, activeCount, dm.maxConcurrent)
			dm.updateTaskStatus(task.ID, "processing")
			dm.processTask(task)
			dm.activeMutex.Lock()
			dm.activeTasks--
			activeCount = dm.activeTasks
			dm.activeMutex.Unlock()
			fmt.Printf("[DownloadWorker-%d] 完成任务: %s (剩余活跃: %d)\n",
				id, task.FileName, activeCount)
		}
	}
	fmt.Printf("[DownloadWorker-%d] 退出\n", id)
}

func (dm *DownloadManager) updateTaskStatus(taskID, status string) {
	dm.tasksMutex.Lock()
	defer dm.tasksMutex.Unlock()
	if task, exists := dm.tasks[taskID]; exists {
		task.Status = status
	}
}

func (dm *DownloadManager) updateTaskProgress(taskID string, progress int, downloaded int64) {
	dm.tasksMutex.Lock()
	defer dm.tasksMutex.Unlock()
	if task, exists := dm.tasks[taskID]; exists {
		task.Progress = progress
		task.Downloaded = downloaded
	}
}

func (dm *DownloadManager) updateTaskError(taskID, errMsg string) {
	dm.tasksMutex.Lock()
	defer dm.tasksMutex.Unlock()
	if task, exists := dm.tasks[taskID]; exists {
		task.Error = errMsg
		task.Status = "error"
	}
}

func (dm *DownloadManager) addCompletedFile(fileSize int64) {
	dm.statsMutex.Lock()
	defer dm.statsMutex.Unlock()
	dm.completedFiles++
	dm.downloadedBytes += fileSize
}

func (dm *DownloadManager) getDownloadStats() map[string]interface{} {
	dm.statsMutex.Lock()
	defer dm.statsMutex.Unlock()
	dm.activeMutex.Lock()
	activeTasks := dm.activeTasks
	dm.activeMutex.Unlock()
	progress := 0.0
	if dm.totalBytes > 0 {
		progress = float64(dm.downloadedBytes) / float64(dm.totalBytes) * 100
	}
	return map[string]interface{}{
		"totalFiles":      dm.totalFiles,
		"completedFiles":  dm.completedFiles,
		"activeTasks":     activeTasks,
		"totalBytes":      dm.totalBytes,
		"downloadedBytes": dm.downloadedBytes,
		"progress":        progress,
	}
}

// processTask 处理单个下载任务
func (dm *DownloadManager) processTask(task *DownloadTask) {
	fmt.Printf("[DownloadManager] 开始处理任务: %s\n", task.FileName)

	// 获取下载链接
	dm.updateTaskAndEmitProgress(task, "downloading", 5, "", 0, task.FileSize, "")
	downloadInfo, err := dm.client.OsDownload(task.DocID, task.Rev, task.FileName)
	if err != nil {
		dm.updateTaskAndEmitProgress(task, "error", 0, fmt.Sprintf("获取下载链接失败: %v", err), 0, task.FileSize, "")
		return
	}
	if len(downloadInfo.AuthRequest) < 2 {
		dm.updateTaskAndEmitProgress(task, "error", 0, "响应格式错误", 0, task.FileSize, "")
		return
	}
	downloadURL := downloadInfo.AuthRequest[1]
	fmt.Printf("[DownloadManager] 下载URL: %s\n", downloadURL)

	// 流式下载
	err = dm.downloadFile(task, downloadURL)
	if err != nil {
		if task.ctx.Err() == context.Canceled {
			dm.updateTaskAndEmitProgress(task, "cancelled", 0, "用户取消", 0, task.FileSize, "")
		} else {
			dm.updateTaskAndEmitProgress(task, "error", 0, fmt.Sprintf("下载失败: %v", err), 0, task.FileSize, "")
		}
		return
	}
	dm.updateTaskAndEmitProgress(task, "completed", 100, "", task.FileSize, task.FileSize, "")
	fmt.Printf("[DownloadManager] 任务完成: %s, 保存路径: %s\n", task.FileName, task.SavePath)
	dm.addCompletedFile(task.FileSize)
}

// downloadFile 流式下载文件
func (dm *DownloadManager) downloadFile(task *DownloadTask, url string) error {
	fmt.Printf("[DownloadManager] 开始流式下载: %s\n", task.FileName)
	req, err := http.NewRequestWithContext(task.ctx, "GET", url, nil)
	if err != nil {
		return fmt.Errorf("创建请求失败: %v", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("HTTP请求失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败，状态码: %d", resp.StatusCode)
	}
	file, err := os.Create(task.SavePath)
	if err != nil {
		return fmt.Errorf("创建文件失败: %v", err)
	}
	defer file.Close()

	buffer := make([]byte, 64*1024)
	var downloaded int64 = 0
	startTime := time.Now()
	for {
		n, readErr := resp.Body.Read(buffer)
		if n > 0 {
			if _, writeErr := file.Write(buffer[:n]); writeErr != nil {
				return fmt.Errorf("写入文件失败: %v", writeErr)
			}
			downloaded += int64(n)
			progress := int(float64(downloaded) / float64(task.FileSize) * 100)
			elapsed := time.Since(startTime).Seconds()
			speed := float64(downloaded) / elapsed / 1024 / 1024 // MB/s
			speedStr := fmt.Sprintf("%.2f MB/s", speed)
			dm.emitProgress(task.ID, task.FileName, "downloading", progress, downloaded, task.FileSize, speedStr, "")
			dm.updateTaskProgress(task.ID, progress, downloaded)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("读取数据失败: %v", readErr)
		}
	}
	fmt.Printf("[DownloadManager] 流式下载完成: %s, 大小: %d bytes\n", task.FileName, downloaded)
	return nil
}

// updateTaskAndEmitProgress 更新任务状态并发送进度事件
func (dm *DownloadManager) updateTaskAndEmitProgress(task *DownloadTask, status string, progress int, errorMsg string, downloaded int64, totalBytes int64, speed string) {
	task.Status = status
	event := DownloadProgress{
		TaskID:     task.ID,
		FileName:   task.FileName,
		Status:     status,
		Progress:   progress,
		Downloaded: downloaded,
		TotalBytes: totalBytes,
		Speed:      speed,
		Error:      errorMsg,
	}
	runtime.EventsEmit(dm.ctx, "download:progress", event)
}

// emitProgress 发送进度事件（供外部调用）
func (dm *DownloadManager) emitProgress(taskID, _ string, status string, progress int, downloaded int64, totalBytes int64, speed string, error string) {
	dm.tasksMutex.RLock()
	task, exists := dm.tasks[taskID]
	dm.tasksMutex.RUnlock()
	if !exists {
		return
	}
	dm.updateTaskAndEmitProgress(task, status, progress, error, downloaded, totalBytes, speed)
}
