package app

import (
	"encoding/json"
	"os"
)

// Config 持久化配置
type Config struct {
	Token          string   `json:"token"`
	RefreshToken   string   `json:"refresh_token"`
	ExcludeFolders []string `json:"exclude_folders"`
}

func (a *App) loadConfig() {
	data, err := os.ReadFile("config.json")
	if err != nil {
		return
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return
	}
	if config.Token != "" {
		a.client = NewCloudClient(cloudBaseURL, config.Token, config.RefreshToken)
	}
	// 加载排除规则
	if a.syncManager != nil && len(config.ExcludeFolders) > 0 {
		a.syncManager.UpdateExcludeRules(config.ExcludeFolders)
	}
}

func (a *App) saveConfig(token, refreshToken string) error {
	config := a.getConfig()
	config.Token = token
	config.RefreshToken = refreshToken
	return a.saveConfigStruct(config)
}

func (a *App) getConfig() Config {
	data, err := os.ReadFile("config.json")
	if err != nil {
		return Config{ExcludeFolders: []string{}}
	}
	var config Config
	json.Unmarshal(data, &config)
	if config.ExcludeFolders == nil {
		config.ExcludeFolders = []string{}
	}
	return config
}

func (a *App) saveConfigStruct(config Config) error {
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile("config.json", data, 0644)
}

// ---------- 排除列表导出方法 ----------

// GetExcludeFolders 获取排除文件夹列表
func (a *App) GetExcludeFolders() []string {
	config := a.getConfig()
	return config.ExcludeFolders
}

// AddExcludeFolder 添加排除文件夹
func (a *App) AddExcludeFolder(folder string) string {
	if folder == "" {
		return "文件夹名不能为空"
	}
	// 验证：不能包含 ..，不能以 / 开头
	if folder == ".." || folder == "." || folder == "" {
		return "无效的文件夹名"
	}
	if len(folder) > 2 && folder[:2] == ".." {
		return "不能包含 .."
	}
	if folder[0] == '/' || folder[0] == '\\' {
		return "不能以路径分隔符开头"
	}
	// 去除首尾空格和斜杠
	folder = cleanFolderName(folder)

	config := a.getConfig()
	// 去重
	for _, f := range config.ExcludeFolders {
		if f == folder {
			return "已存在该规则"
		}
	}
	config.ExcludeFolders = append(config.ExcludeFolders, folder)
	if err := a.saveConfigStruct(config); err != nil {
		return "保存失败: " + err.Error()
	}
	// 更新同步管理器
	if a.syncManager != nil {
		a.syncManager.UpdateExcludeRules(config.ExcludeFolders)
	}
	return "添加成功"
}

// RemoveExcludeFolder 删除排除文件夹
func (a *App) RemoveExcludeFolder(folder string) string {
	config := a.getConfig()
	newList := []string{}
	found := false
	for _, f := range config.ExcludeFolders {
		if f == folder {
			found = true
			continue
		}
		newList = append(newList, f)
	}
	if !found {
		return "规则不存在"
	}
	config.ExcludeFolders = newList
	if err := a.saveConfigStruct(config); err != nil {
		return "保存失败: " + err.Error()
	}
	if a.syncManager != nil {
		a.syncManager.UpdateExcludeRules(config.ExcludeFolders)
	}
	return "删除成功"
}

func cleanFolderName(folder string) string {
	// 去除首尾空格
	folder = trimSpace(folder)
	// 去除尾部的 /
	folder = trimSuffix(folder, "/")
	folder = trimSuffix(folder, "\\")
	return folder
}

func trimSpace(s string) string {
	for len(s) > 0 && s[0] == ' ' {
		s = s[1:]
	}
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

func trimSuffix(s, suffix string) string {
	if len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix {
		return s[:len(s)-len(suffix)]
	}
	return s
}
