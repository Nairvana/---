package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App struct - Wails 主应用结构体
type App struct {
	ctx             context.Context
	client          *CloudClient
	uploadManager   *UploadManager
	downloadManager *DownloadManager
	dirMonitor      *DirectoryMonitor
	syncManager     *SyncManager
}

func NewApp() *App {
	return &App{}
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.loadConfig()
	a.uploadManager = NewUploadManager(a.client, ctx)
	a.downloadManager = NewDownloadManager(a.client, ctx)
	a.dirMonitor = NewDirectoryMonitor(a.client, ctx)

	if a.client != nil {
		a.syncManager = NewSyncManager(ctx, a.client, a.uploadManager, a.downloadManager, rootDocID)
	}
}

// ==================== Wails导出方法 ====================

// CheckConnection 检查是否已配置有效凭证
func (a *App) CheckConnection() bool {
	return a.client != nil
}

// SaveCredential 验证并保存 Bearer Token
func (a *App) SaveCredential(token, refreshToken string) string {
	testClient := NewCloudClient(cloudBaseURL, token, refreshToken)
	_, err := testClient.GetFileList(rootDocID)
	if err != nil {
		return fmt.Sprintf("凭证无效: %v", err)
	}
	if err := a.saveConfig(token, refreshToken); err != nil {
		return "保存配置失败"
	}
	a.client = testClient
	if a.uploadManager != nil {
		a.uploadManager.SetClient(a.client)
	}
	if a.downloadManager != nil {
		a.downloadManager.SetClient(a.client)
	}
	if a.dirMonitor != nil {
		a.dirMonitor.SetClient(a.client) // ← 新增
	}
	if a.syncManager != nil {
		a.syncManager.UpdateClient(a.client) // ← 新增
	}

	return "连接成功"
}

// UpdateCredential 手动更新凭证
func (a *App) UpdateCredential(token, refreshToken string) string {
	if a.client == nil {
		return "未初始化客户端"
	}
	testClient := NewCloudClient(cloudBaseURL, token, refreshToken)
	_, err := testClient.GetFileList(rootDocID)
	if err != nil {
		return fmt.Sprintf("新凭证无效: %v", err)
	}
	if err := a.saveConfig(token, refreshToken); err != nil {
		return "保存配置失败"
	}
	a.client = testClient
	if a.uploadManager != nil {
		a.uploadManager.SetClient(a.client)
	}
	if a.downloadManager != nil {
		a.downloadManager.SetClient(a.client)
	}
	if a.dirMonitor != nil {
		a.dirMonitor.SetClient(a.client) // ← 新增
	}
	if a.syncManager != nil {
		a.syncManager.UpdateClient(a.client) // ← 新增
	}

	return "凭证更新成功"
}

// RefreshToken 手动触发 token 刷新（当前不支持自动刷新）
func (a *App) RefreshToken() string {
	return "当前认证方式不支持自动刷新，请手动更新凭证"
}

// GetRootDocID 返回硬编码的根目录标识
func (a *App) GetRootDocID() string {
	return rootDocID
}

// GetFileList 获取指定 docid 目录的文件列表
func (a *App) GetFileList(docid string) (map[string]interface{}, error) {
	if a.client == nil {
		return nil, fmt.Errorf("未连接云盘，请先设置凭证")
	}
	return a.client.GetFileList(docid)
}

// CreateFolder 创建新文件夹并返回更新后的文件列表
func (a *App) CreateFolder(parentDocID string, name string) (map[string]interface{}, error) {
	if a.client == nil {
		return nil, fmt.Errorf("未连接云盘，请先设置凭证")
	}
	_, err := a.client.CreateDir(parentDocID, name)
	if err != nil {
		return nil, fmt.Errorf("创建文件夹失败: %v", err)
	}
	return a.client.GetFileList(parentDocID)
}

// UploadFile 同步上传（保留兼容）
func (a *App) UploadFile(docid string, path string) (string, error) {
	if a.client == nil {
		return "", fmt.Errorf("未连接云盘，请先设置凭证")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开文件失败: %v", err)
	}
	defer file.Close()
	err = a.client.UploadFile(docid, filepath.Base(path), file)
	if err != nil {
		return "", fmt.Errorf("上传文件失败: %v", err)
	}
	return "上传成功", nil
}

// DownloadFile 同步下载（保留兼容）
func (a *App) DownloadFile(docid string, path string) (string, error) {
	if a.client == nil {
		return "", fmt.Errorf("未连接云盘，请先设置凭证")
	}
	err := a.client.DownloadFile(docid, path)
	if err != nil {
		return "", fmt.Errorf("下载文件失败: %v", err)
	}
	return "下载成功", nil
}

// DeleteFile 删除文件
func (a *App) DeleteFile(docid string) (string, error) {
	if a.client == nil {
		return "", fmt.Errorf("未连接云盘，请先设置凭证")
	}
	err := a.client.DeleteFile(docid)
	if err != nil {
		return "", fmt.Errorf("删除文件失败: %v", err)
	}
	return "删除成功", nil
}

// RenameFile 重命名文件
func (a *App) RenameFile(docid string, newName string) (string, error) {
	if a.client == nil {
		return "", fmt.Errorf("未连接云盘，请先设置凭证")
	}
	err := a.client.RenameFile(docid, newName)
	if err != nil {
		return "", fmt.Errorf("重命名文件失败: %v", err)
	}
	return "重命名成功", nil
}

// OpenFile 打开文件（使用系统默认程序）
func (a *App) OpenFile(path string) error {
	return openWithSystem(path)
}

// OpenFolder 打开文件夹（使用系统资源管理器）
func (a *App) OpenFolder(path string) error {
	return openWithSystem(path)
}

// SelectFile 选择单个文件
func (a *App) SelectFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择文件",
		Filters: []runtime.FileFilter{
			{DisplayName: "所有文件(*.*)", Pattern: "*.*"},
		},
	})
}

// SelectFiles 选择多个文件
func (a *App) SelectFiles() ([]string, error) {
	return runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择要上传的文件（可多选）",
		Filters: []runtime.FileFilter{
			{DisplayName: "所有文件(*.*)", Pattern: "*.*"},
		},
	})
}

// SelectSavePath 打开文件保存对话框
func (a *App) SelectSavePath(defaultName string) (string, error) {
	return runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "选择保存位置",
		DefaultFilename: defaultName,
	})
}

// SelectDirectory 打开文件夹选择对话框
func (a *App) SelectDirectory() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择同步目录",
	})
}

// ---------- 同步导出方法 ----------

// StartSync 启动同步
func (a *App) StartSync(rootPath string) string {
	if a.syncManager == nil {
		return "同步管理器未初始化"
	}
	cfg := &SyncConfig{
		RootPath: rootPath,
		SyncMode: "bidirectional",
	}
	if err := a.syncManager.Start(cfg); err != nil {
		return fmt.Sprintf("启动同步失败: %v", err)
	}
	return "同步已启动"
}

// StopSync 停止同步
func (a *App) StopSync() string {
	fmt.Println("[App] StopSync 被调用")
	if a.syncManager == nil {
		return "同步管理器未初始化"
	}
	if err := a.syncManager.Stop(); err != nil {
		return fmt.Sprintf("停止同步失败: %v", err)
	}
	return "同步已停止"
}

// GetSyncStatus 获取同步状态
func (a *App) GetSyncStatus() *SyncStatus {
	if a.syncManager == nil {
		return &SyncStatus{IsRunning: false}
	}
	return a.syncManager.GetStatus()
}

// AddUploadTask 添加上传任务
func (a *App) AddUploadTask(filePath string, parentDocID string) string {
	if a.uploadManager == nil || a.uploadManager.client == nil {
		return ""
	}
	return a.uploadManager.AddUploadTask(filePath, parentDocID)
}

// CancelUpload 取消上传
func (a *App) CancelUpload(taskID string) bool {
	if a.uploadManager == nil {
		return false
	}
	return a.uploadManager.CancelUpload(taskID)
}

// GetUploadTasks 获取所有上传任务列表
func (a *App) GetUploadTasks() []map[string]interface{} {
	if a.uploadManager == nil {
		return []map[string]interface{}{}
	}
	return a.uploadManager.GetUploadTasks()
}

// GetUploadStats 获取上传统计信息
func (a *App) GetUploadStats() map[string]interface{} {
	if a.uploadManager == nil {
		return map[string]interface{}{
			"totalFiles": 0, "completedFiles": 0, "totalBytes": 0,
			"uploadedBytes": 0, "activeTasks": 0, "progress": 0,
		}
	}
	return a.uploadManager.GetUploadStats()
}

// GetActiveTasksCount 获取当前活跃任务数
func (a *App) GetActiveTasksCount() int {
	if a.uploadManager == nil {
		return 0
	}
	return a.uploadManager.GetActiveTasksCount()
}

// AddDownloadTask 添加下载任务
func (a *App) AddDownloadTask(docid string, rev string, fileName string, fileSize int64, savePath string) string {
	if a.downloadManager == nil || a.downloadManager.client == nil {
		return ""
	}
	return a.downloadManager.AddDownloadTask(docid, rev, fileName, fileSize, savePath)
}

// CancelDownload 取消下载
func (a *App) CancelDownload(taskID string) bool {
	if a.downloadManager == nil {
		return false
	}
	return a.downloadManager.CancelDownload(taskID)
}

// GetDownloadTasks 获取所有下载任务列表
func (a *App) GetDownloadTasks() []map[string]interface{} {
	if a.downloadManager == nil {
		return []map[string]interface{}{}
	}
	return a.downloadManager.GetDownloadTasks()
}

// GetDownloadStats 获取下传统计信息
func (a *App) GetDownloadStats() map[string]interface{} {
	if a.downloadManager == nil {
		return map[string]interface{}{
			"totalFiles": 0, "completedFiles": 0, "totalBytes": 0,
			"downloadedBytes": 0, "activeTasks": 0, "progress": 0,
		}
	}
	return a.downloadManager.GetDownloadStats()
}

// GetActiveDownloadTasksCount 获取当前活跃下载任务数
func (a *App) GetActiveDownloadTasksCount() int {
	if a.downloadManager == nil {
		return 0
	}
	return a.downloadManager.GetActiveDownloadTasksCount()
}

// GetFileMetadata 获取文件元数据（包含 rev）
func (a *App) GetFileMetadata(docid string) (map[string]interface{}, error) {
	if a.client == nil {
		return nil, fmt.Errorf("未连接云盘，请先设置凭证")
	}
	metadata, err := a.client.GetFileMetadata(docid)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"docid":        metadata.DocID,
		"rev":          metadata.Rev,
		"name":         metadata.Name,
		"size":         metadata.Size,
		"modified":     metadata.Modified,
		"editor":       metadata.Editor,
		"client_mtime": metadata.ClientMtime,
	}, nil
}

// WatchDirectory 开始监控指定目录
func (a *App) WatchDirectory(docid string, name string) {
	if a.dirMonitor == nil {
		return
	}
	a.dirMonitor.WatchDirectory(docid, name)
}

// UnwatchDirectory 停止监控指定目录
func (a *App) UnwatchDirectory(docid string) {
	if a.dirMonitor == nil {
		return
	}
	a.dirMonitor.UnwatchDirectory(docid)
}

// GetWatchedDirectories 获取正在监控的目录列表
func (a *App) GetWatchedDirectories() []map[string]interface{} {
	if a.dirMonitor == nil {
		return []map[string]interface{}{}
	}
	return a.dirMonitor.GetWatchedDirectories()
}
