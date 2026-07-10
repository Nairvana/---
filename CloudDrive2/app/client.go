package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"
)

// ==================== 云盘API客户端 ====================

const cloudBaseURL = "https://pan.ncepu.edu.cn"
const rootDocID = "gns://23379F15D3774811A7B12E18E569AF8E/39C5FE6A54414FCB9A30466D54854798"

type CloudClient struct {
	BaseURL      string
	Token        string
	RefreshToken string
	Client       *http.Client
}

// RenameFile 重命名文件
func (c *CloudClient) RenameFile(docid string, newName string) error {
	requestBody := map[string]interface{}{
		"docid": docid,
		"name":  newName,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return err
	}
	url := c.BaseURL + "/api/efast/v1/file/rename"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("重命名失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	return nil
}

// DeleteFile 删除文件
func (c *CloudClient) DeleteFile(docid string) error {
	requestBody := map[string]interface{}{
		"docid": docid,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return err
	}
	url := c.BaseURL + "/api/efast/v1/file/delete"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("删除失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	return nil
}

// DownloadFile 同步下载（保留兼容，实际用异步下载）
func (c *CloudClient) DownloadFile(docid string, path string) error {
	// 这个方法仅用于保持接口兼容，实际下载用 DownloadManager
	return fmt.Errorf("请使用 AddDownloadTask 进行异步下载")
}

// UploadFile 同步上传（保留兼容，实际用异步上传）
func (c *CloudClient) UploadFile(docid string, fileName string, file io.Reader) error {
	// 这个方法仅用于保持接口兼容，实际使用 UploadManager
	return fmt.Errorf("请使用 AddUploadTask 进行异步上传")
}

func NewCloudClient(baseURL, token, refreshToken string) *CloudClient {
	return &CloudClient{
		BaseURL:      baseURL,
		Token:        token,
		RefreshToken: refreshToken,
		Client:       &http.Client{Timeout: 30 * time.Second}, // 建议设置超时
	}
}

// GetFileList 获取目录文件列表
func (c *CloudClient) GetFileList(docid string) (map[string]interface{}, error) {
	requestBody := map[string]interface{}{
		"docid":      docid,
		"sort_type":  1,
		"start":      0,
		"limit":      1000,
		"authtype":   1,
		"web":        1,
		"folderflag": 0,
		"isdesc":     0,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, err
	}
	url := c.BaseURL + "/api/efast/v1/dir/list"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取列表失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v", err)
	}
	return result, nil
}

// CreateDir 创建目录
func (c *CloudClient) CreateDir(parentDocID, name string) (string, error) {
	requestBody := map[string]interface{}{
		"docid": parentDocID,
		"name":  name,
		"ondup": 1,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return "", err
	}
	url := c.BaseURL + "/api/efast/v1/dir/create"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("创建失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("解析响应失败: %v", err)
	}
	// 提取 docid
	if data, ok := result["data"].(map[string]interface{}); ok {
		if id, ok := data["docid"].(string); ok && id != "" {
			return id, nil
		}
	}
	if id, ok := result["docid"].(string); ok && id != "" {
		return id, nil
	}
	if id, ok := result["id"].(string); ok && id != "" {
		return id, nil
	}
	return "", fmt.Errorf("未找到docid")
}

// ---------- 上传核心接口 ----------

// PreUploadResult 预上传结果
type PreUploadResult struct {
	Match    bool
	SliceMD5 string
}

// PreUpload 预上传/秒传检测
func (c *CloudClient) PreUpload(parentDocID string, fileName string, fileSize int64, fileHash string) (*PreUploadResult, error) {
	fmt.Printf("[PreUpload] 开始 - 文件: %s, 大小: %d, MD5: %s\n", fileName, fileSize, fileHash)
	sliceMD5 := fileHash
	requestBody := map[string]interface{}{
		"slice_md5": sliceMD5,
		"length":    fileSize,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, err
	}
	url := c.BaseURL + "/api/efast/v1/file/predupload"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")
	req.Header.Set("X-Language", "zh-CN")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("预上传失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v", err)
	}
	preResult := &PreUploadResult{SliceMD5: sliceMD5}
	if match, ok := result["match"].(bool); ok {
		preResult.Match = match
	}
	fmt.Printf("[PreUpload] 匹配结果: %v\n", preResult.Match)
	return preResult, nil
}

// OsBeginUploadResult osbeginupload 响应
type OsBeginUploadResult struct {
	AuthRequest []string
	DocID       string
	Name        string
	Rev         string
}

// OsBeginUpload 开始上传
func (c *CloudClient) OsBeginUpload(parentDocID string, fileName string, fileSize int64) (*OsBeginUploadResult, error) {
	fmt.Printf("[OsBeginUpload] 开始 - 文件: %s, 大小: %d\n", fileName, fileSize)
	requestBody := map[string]interface{}{
		"docid":        parentDocID,
		"name":         fileName,
		"length":       fileSize,
		"ondup":        1,
		"usehttps":     true,
		"reqmethod":    "POST",
		"client_mtime": time.Now().UnixNano() / 1000,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, err
	}
	url := c.BaseURL + "/api/efast/v1/file/osbeginupload"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")
	req.Header.Set("X-Language", "zh-CN")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("开始上传失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v", err)
	}
	authRaw, ok := result["authrequest"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("响应中缺少 authrequest 字段")
	}
	authRequest := make([]string, len(authRaw))
	for i, v := range authRaw {
		if str, ok := v.(string); ok {
			authRequest[i] = str
		}
	}
	uploadResult := &OsBeginUploadResult{AuthRequest: authRequest}
	if docid, ok := result["docid"].(string); ok {
		uploadResult.DocID = docid
	}
	if name, ok := result["name"].(string); ok {
		uploadResult.Name = name
	}
	if rev, ok := result["rev"].(string); ok {
		uploadResult.Rev = rev
	}
	fmt.Printf("[OsBeginUpload] DocID: %s, Rev: %s\n", uploadResult.DocID, uploadResult.Rev)
	return uploadResult, nil
}

// DUploadResult dupload 响应
type DUploadResult struct {
	DocID    string `json:"docid"`
	Editor   string `json:"editor"`
	Modified int64  `json:"modified"`
	Name     string `json:"name"`
	Rev      string `json:"rev"`
	Success  bool   `json:"success"`
}

// DUpload 秒传创建文件引用
func (c *CloudClient) DUpload(parentDocID string, fileName string, fileSize int64, fileHash string, crc32 string) (*DUploadResult, error) {
	fmt.Printf("[DUpload] 秒传 - 文件: %s, MD5: %s\n", fileName, fileHash)
	requestBody := map[string]interface{}{
		"docid":        parentDocID,
		"name":         fileName,
		"length":       fileSize,
		"md5":          fileHash,
		"ondup":        1,
		"csflevel":     0,
		"client_mtime": time.Now().UnixNano() / 1000,
		"crc32":        crc32,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, err
	}
	url := c.BaseURL + "/api/efast/v1/file/dupload"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")
	req.Header.Set("X-Language", "zh-CN")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("秒传失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result DUploadResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v", err)
	}
	fmt.Printf("[DUpload] 秒传成功, DocID: %s\n", result.DocID)
	return &result, nil
}

// UploadToS3 上传到S3
func (c *CloudClient) UploadToS3(ctx context.Context, task *UploadTask, beginResult *OsBeginUploadResult, progressCallback func(int)) error {
	if len(beginResult.AuthRequest) < 7 {
		return fmt.Errorf("authrequest 数组长度不足")
	}
	s3URL := beginResult.AuthRequest[1]
	awsAccessKeyID := strings.TrimPrefix(beginResult.AuthRequest[2], "AWSAccessKeyId: ")
	contentType := strings.TrimPrefix(beginResult.AuthRequest[3], "Content-Type: ")
	policy := strings.TrimPrefix(beginResult.AuthRequest[4], "Policy: ")
	signature := strings.TrimPrefix(beginResult.AuthRequest[5], "Signature: ")
	key := strings.TrimPrefix(beginResult.AuthRequest[6], "key: ")
	fmt.Printf("[UploadToS3] S3 URL: %s, Key: %s\n", s3URL, key)

	file, err := os.Open(task.FilePath)
	if err != nil {
		return fmt.Errorf("打开文件失败: %v", err)
	}
	defer file.Close()

	// 读取整个文件（建议优化为分片）
	fileData, err := io.ReadAll(file)
	if err != nil {
		return fmt.Errorf("读取文件失败: %v", err)
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	writer.WriteField("AWSAccessKeyId", awsAccessKeyID)
	writer.WriteField("Content-Type", contentType)
	writer.WriteField("Policy", policy)
	writer.WriteField("Signature", signature)
	writer.WriteField("key", key)
	part, err := writer.CreateFormFile("file", task.FileName)
	if err != nil {
		return fmt.Errorf("创建表单文件失败: %v", err)
	}
	if _, err := part.Write(fileData); err != nil {
		return fmt.Errorf("写入文件数据失败: %v", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("关闭writer失败: %v", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", s3URL, body)
	if err != nil {
		return fmt.Errorf("创建请求失败: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("S3上传请求失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("S3上传失败，状态码: %d，响应: %s", resp.StatusCode, string(bodyBytes))
	}
	fmt.Printf("[UploadToS3] S3上传成功\n")
	if progressCallback != nil {
		progressCallback(100)
	}
	return nil
}

// OsEndUpload 结束上传
func (c *CloudClient) OsEndUpload(docid string, rev string) error {
	fmt.Printf("[OsEndUpload] DocID: %s, Rev: %s\n", docid, rev)
	requestBody := map[string]interface{}{
		"csflevel": 0,
		"docid":    docid,
		"rev":      rev,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return err
	}
	url := c.BaseURL + "/api/efast/v1/file/osendupload"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")
	req.Header.Set("X-Language", "zh-CN")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("结束上传失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	fmt.Printf("[OsEndUpload] 结束上传成功\n")
	return nil
}

// UploadFileData 完整三步上传（内部处理秒传）
func (c *CloudClient) UploadFileData(ctx context.Context, task *UploadTask, progressCallback func(int)) (*UploadResult, error) {
	fmt.Printf("[UploadFileData] 开始上传: %s\n", task.FileName)

	// 1. 秒传检测
	preResult, err := c.PreUpload(task.ParentDocID, task.FileName, task.FileSize, task.FileHash)
	if err != nil {
		return nil, fmt.Errorf("预上传失败: %v", err)
	}
	if preResult.Match {
		// 直接调用 dupload
		dResult, err := c.DUpload(task.ParentDocID, task.FileName, task.FileSize, task.FileHash, task.CRC32)
		if err != nil {
			return nil, fmt.Errorf("秒传失败: %v", err)
		}
		return &UploadResult{UploadID: dResult.DocID}, nil
	}

	// 2. 开始上传
	beginResult, err := c.OsBeginUpload(task.ParentDocID, task.FileName, task.FileSize)
	if err != nil {
		return nil, fmt.Errorf("开始上传失败: %v", err)
	}
	// 3. S3上传
	if err := c.UploadToS3(ctx, task, beginResult, progressCallback); err != nil {
		if ctx.Err() == context.Canceled {
			return nil, fmt.Errorf("用户取消")
		}
		return nil, fmt.Errorf("S3上传失败: %v", err)
	}
	// 4. 结束上传
	if err := c.OsEndUpload(beginResult.DocID, beginResult.Rev); err != nil {
		return nil, fmt.Errorf("结束上传失败: %v", err)
	}
	return &UploadResult{UploadID: beginResult.DocID}, nil
}

// UploadResult 上传结果
type UploadResult struct {
	UploadID string
}

// ---------- 下载核心接口 ----------

// OsDownloadResult osdownload 响应
type OsDownloadResult struct {
	AuthRequest []string
	Rev         string
	Name        string
	Size        int64
	ClientMtime int64
}

// OsDownload 获取下载链接
func (c *CloudClient) OsDownload(docid string, rev string, saveName string) (*OsDownloadResult, error) {
	fmt.Printf("[OsDownload] DocID: %s, Rev: %s, 文件名: %s\n", docid, rev, saveName)
	requestBody := map[string]interface{}{
		"authtype": "QUERY_STRING",
		"docid":    docid,
		"rev":      rev,
		"savename": saveName,
		"usehttps": true,
	}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, err
	}
	url := c.BaseURL + "/api/efast/v1/file/osdownload"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")
	req.Header.Set("X-Language", "zh-CN")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取下载链接失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result OsDownloadResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v", err)
	}
	fmt.Printf("[OsDownload] 获取成功, URL: %s\n", result.AuthRequest[1])
	return &result, nil
}

// ---------- 文件元数据 ----------

type FileMetadata struct {
	DocID       string `json:"docid"`
	Rev         string `json:"rev"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Modified    int64  `json:"modified"`
	Editor      string `json:"editor"`
	ClientMtime int64  `json:"client_mtime"`
}

// GetFileMetadata 获取文件元数据
func (c *CloudClient) GetFileMetadata(docid string) (*FileMetadata, error) {
	fmt.Printf("[GetFileMetadata] DocID: %s\n", docid)
	requestBody := map[string]interface{}{"docid": docid}
	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, err
	}
	url := c.BaseURL + "/api/efast/v1/file/metadata"
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", c.BaseURL+"/")
	req.Header.Set("X-Language", "zh-CN")

	resp, err := c.doRequestWithRetry(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取元数据失败，状态码: %d，响应: %s", resp.StatusCode, string(body))
	}
	var result FileMetadata
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析响应失败: %v", err)
	}
	fmt.Printf("[GetFileMetadata] Rev: %s\n", result.Rev)
	return &result, nil
}

// ---------- 认证与请求辅助 ----------

// TryRefreshToken 不支持自动刷新
func (c *CloudClient) TryRefreshToken() (string, error) {
	return "", fmt.Errorf("当前认证方式不支持自动刷新，请手动更新凭证")
}

// doRequestWithRetry 带重试的请求（401 直接返回错误）
func (c *CloudClient) doRequestWithRetry(req *http.Request) (*http.Response, error) {
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		return nil, fmt.Errorf("unauthorized")
	}
	return resp, nil
}
