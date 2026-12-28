package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var backupFileNamePattern = regexp.MustCompile(`^(.*)_(\d{8}_\d{6}_all\.json)$`)

type BackupDiffPreview struct {
	Success        bool     `json:"success"`
	Message        string   `json:"message"`
	SourceAlias    string   `json:"sourceAlias"`
	TargetAlias    string   `json:"targetAlias"`
	BackupCount    int      `json:"backupCount"`
	CurrentCount   int      `json:"currentCount"`
	Added          []string `json:"added"`
	Removed        []string `json:"removed"`
	Modified       []string `json:"modified"`
	BindIPWarnings []string `json:"bindIpWarnings,omitempty"`
}

func (s *Service) BackupNow(alias string) (BackupFile, error) {
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return BackupFile{}, err
	}
	data, err := buildPortableAllJSON(configs)
	if err != nil {
		return BackupFile{}, err
	}
	return s.saveBackupSnapshot(alias, data)
}

// BackupAllJSON 根据本地完整节点配置生成标准 sing-box all.json，并保存到内部备份目录。
// 不连接或修改远程 VPS，生成的文件可直接通过备份列表执行还原部署。
func (s *Service) BackupAllJSON(alias string) (BackupFile, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return BackupFile{}, errors.New("VPS 不能为空")
	}
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return BackupFile{}, err
	}
	data, err := buildPortableAllJSON(configs)
	if err != nil {
		return BackupFile{}, err
	}
	return s.saveBackupSnapshot(alias, data)
}

// buildPortableAllJSON 是备份、还原 JSON 和在线查看共用的唯一序列化入口。
// 输出始终是标准 sing-box all.json，去除本地 share/metadata，并使用固定缩进和结尾换行，
// 从而保证“立即备份”和“保存还原 JSON”生成的文件内容完全一致。
func buildPortableAllJSON(configs map[string]map[string]any) ([]byte, error) {
	if len(configs) == 0 {
		return nil, errors.New("当前 VPS 没有本地节点配置")
	}
	if err := validateNodeConfigMap(configs); err != nil {
		return nil, fmt.Errorf("本地节点配置无法生成可还原 all.json: %w", err)
	}

	var value any
	if err := json.Unmarshal(buildAllJSON(configs), &value); err != nil {
		return nil, fmt.Errorf("生成 all.json 失败: %w", err)
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("格式化 all.json 失败: %w", err)
	}
	return append(data, '\n'), nil
}

func safeVPSDirName(alias string) string {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return "default"
	}
	encoded := url.QueryEscape(alias)
	re := regexp.MustCompile(`[\\/:*?"<>|]+`)
	safe := re.ReplaceAllString(encoded, "_")
	if safe == "" {
		return "default"
	}
	return safe
}

func (s *Service) saveBackupSnapshot(alias string, data []byte) (BackupFile, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return BackupFile{}, errors.New("VPS 不能为空")
	}
	if len(data) == 0 {
		return BackupFile{}, errors.New("没有可保存的备份内容")
	}
	dir := filepath.Join(s.dataDir, "bk", safeVPSDirName(alias))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return BackupFile{}, err
	}

	encodedAlias := url.QueryEscape(alias)
	var path, displayName string
	var file *os.File
	for attempt := 0; attempt < 1000; attempt++ {
		stamp := time.Now().Add(time.Duration(attempt) * time.Second).Format("20060102_150405")
		physicalName := fmt.Sprintf("~%s_%s_all.json", encodedAlias, stamp)
		candidate := filepath.Join(dir, physicalName)
		created, err := os.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return BackupFile{}, err
		}
		path = candidate
		displayName = fmt.Sprintf("%s_%s_all.json", alias, stamp)
		file = created
		break
	}
	if file == nil {
		return BackupFile{}, errors.New("备份文件名生成失败，请稍后重试")
	}
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(path)
	}
	if _, err := file.Write(data); err != nil {
		cleanup()
		return BackupFile{}, err
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return BackupFile{}, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return BackupFile{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		_ = os.Remove(path)
		return BackupFile{}, fmt.Errorf("读取备份文件信息失败: %w", err)
	}
	pruneOldBackups(dir, 30)
	return BackupFile{Name: displayName, Path: path, SourceAlias: alias, Size: info.Size(), Modified: info.ModTime().Format("2006-01-02 15:04:05")}, nil
}

func pruneOldBackups(dir string, maxKeep int) {
	if maxKeep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxKeep {
		return
	}
	type fileItem struct {
		path    string
		modTime time.Time
	}
	list := make([]fileItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), "_all.json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		list = append(list, fileItem{path: filepath.Join(dir, entry.Name()), modTime: info.ModTime()})
	}
	if len(list) <= maxKeep {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].modTime.After(list[j].modTime)
	})
	for _, old := range list[maxKeep:] {
		_ = os.Remove(old.path)
	}
}

func backupDisplayInfo(physicalName string) (string, string) {
	matched := backupFileNamePattern.FindStringSubmatch(physicalName)
	if len(matched) != 3 {
		return physicalName, ""
	}
	alias := matched[1]
	if strings.HasPrefix(alias, "~") {
		if decoded, err := url.QueryUnescape(strings.TrimPrefix(alias, "~")); err == nil {
			alias = decoded
		}
	}
	return fmt.Sprintf("%s_%s", alias, matched[2]), alias
}

func (s *Service) ReadNodeJSON(alias string, filename string) (string, error) {
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return "", err
	}
	config, ok := configs[filename]
	if !ok {
		return "", errors.New("节点不存在")
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Service) ReadAllJSON(alias string) (string, error) {
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return "", err
	}
	data, err := buildPortableAllJSON(configs)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Service) SaveNodeJSONAndDeploy(alias string, filename string, text string) CommandResult {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	oldConfig, ok := configs[filename]
	if !ok {
		return CommandResult{Success: false, ExitCode: -1, Message: "节点不存在"}
	}
	oldConfigs := cloneNodeConfigMap(configs)
	var config map[string]any
	if err := json.Unmarshal([]byte(text), &config); err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "JSON 格式错误: " + err.Error()}
	}
	if _, ok := config["metadata"]; !ok {
		if oldMeta, ok := oldConfig["metadata"].(map[string]any); ok && len(oldMeta) > 0 {
			config["metadata"] = cloneMap(oldMeta)
		}
	}
	if _, ok := config["share"]; !ok {
		if oldShare, ok := oldConfig["share"].(map[string]any); ok && len(oldShare) > 0 {
			config["share"] = cloneMap(oldShare)
		}
	}
	configs[filename] = config
	if err := validateNodeConfigMap(configs); err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	return s.saveAndDeployNodeConfigs(alias, configs, oldConfigs, "节点 JSON 已保存并发布生效", "发布失败")
}

func (s *Service) SaveAllJSONAndDeploy(alias string, text string) CommandResult {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	oldConfigs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	configs, err := parseNodeConfigText(text)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	restoreLocalShareMetadata(configs, oldConfigs)
	if err := validateNodeConfigMap(configs); err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	message := fmt.Sprintf("JSON 已保存并发布生效，节点数：%d", len(configs))
	return s.saveAndDeployNodeConfigs(alias, configs, oldConfigs, message, "发布失败")
}

func (s *Service) ImportAllJSONAndDeploy(alias string, text string) CommandResult {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	oldConfigs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	configs, err := parseNodeConfigText(text)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	restoreLocalShareMetadata(configs, oldConfigs)
	markImportedMetadata(configs, time.Now().UTC().Format(time.RFC3339Nano))
	if err := validateNodeConfigMap(configs); err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	message := fmt.Sprintf("备份已导入并发布生效，节点数：%d", len(configs))
	return s.saveAndDeployNodeConfigs(alias, configs, oldConfigs, message, "导入发布失败")
}

// RestoreBackup 安全还原备份到指定 VPS。
// 具备强拦截硬屏障：如果备份文件的来源服务器与当前 targetAlias 不一致，将直接硬拦截并拒绝还原，防止误将其他服务器配置覆盖当前服务器。
func (s *Service) RestoreBackup(targetAlias string, backupPath string) CommandResult {
	targetAlias = strings.TrimSpace(targetAlias)
	if targetAlias == "" {
		return CommandResult{Success: false, ExitCode: -1, Message: "目标 VPS 不能为空"}
	}
	resolvedPath, err := s.resolveBackupPath(backupPath)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "备份路径无效: " + err.Error()}
	}
	content, err := s.ReadBackup(resolvedPath)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "读取备份内容失败: " + err.Error()}
	}

	fileName := filepath.Base(resolvedPath)
	_, sourceAlias := backupDisplayInfo(fileName)
	if sourceAlias == "" {
		parentDir := filepath.Base(filepath.Dir(resolvedPath))
		if parentDir != "bk" && parentDir != "." && parentDir != "" {
			if decoded, unErr := url.QueryUnescape(parentDir); unErr == nil {
				sourceAlias = decoded
			} else {
				sourceAlias = parentDir
			}
		}
	}

	if sourceAlias != "" && !strings.EqualFold(strings.TrimSpace(sourceAlias), targetAlias) {
		return CommandResult{
			Success:  false,
			ExitCode: -1,
			Message:  fmt.Sprintf("安全拦截：该备份来源为 [%s]，与当前操作的服务器 [%s] 不一致！已阻止覆盖还原。如需跨服务器复制，请使用“迁移部署”。", sourceAlias, targetAlias),
		}
	}
	_, _ = s.BackupNow(targetAlias)
	return s.ImportAllJSONAndDeploy(targetAlias, content)
}

// PreviewBackupDiff 对比备份文件与目标 VPS 当前本地配置的差异，并检测跨机迁移时的 bind_address 风险。
func (s *Service) PreviewBackupDiff(targetAlias string, backupPath string) (BackupDiffPreview, error) {
	targetAlias = strings.TrimSpace(targetAlias)
	resolvedPath, err := s.resolveBackupPath(backupPath)
	if err != nil {
		return BackupDiffPreview{Success: false, Message: "备份路径无效: " + err.Error()}, nil
	}
	content, err := s.ReadBackup(resolvedPath)
	if err != nil {
		return BackupDiffPreview{Success: false, Message: "读取备份失败: " + err.Error()}, nil
	}
	backupConfigs, err := parseNodeConfigText(content)
	if err != nil {
		return BackupDiffPreview{Success: false, Message: "备份内容解析失败: " + err.Error()}, nil
	}
	currentConfigs, _ := s.loadNodeConfigMap(targetAlias)
	_, sourceAlias := backupDisplayInfo(filepath.Base(resolvedPath))
	preview := BackupDiffPreview{
		Success:      true,
		SourceAlias:  sourceAlias,
		TargetAlias:  targetAlias,
		BackupCount:  len(backupConfigs),
		CurrentCount: len(currentConfigs),
		Added:        []string{},
		Removed:      []string{},
		Modified:     []string{},
	}
	for fn, bCfg := range backupConfigs {
		cCfg, exists := currentConfigs[fn]
		if !exists {
			preview.Added = append(preview.Added, extractNodeTag(bCfg))
		} else {
			bRaw, _ := json.Marshal(buildAllJSON(map[string]map[string]any{fn: bCfg}))
			cRaw, _ := json.Marshal(buildAllJSON(map[string]map[string]any{fn: cCfg}))
			if !bytes.Equal(bRaw, cRaw) {
				preview.Modified = append(preview.Modified, extractNodeTag(bCfg))
			}
		}
		if sourceAlias != "" && targetAlias != "" && !strings.EqualFold(sourceAlias, targetAlias) {
			if outs, ok := bCfg["outbounds"].([]any); ok {
				for _, rawOut := range outs {
					if ob, ok := rawOut.(map[string]any); ok {
						if bindIP := asString(ob["inet4_bind_address"]); bindIP != "" {
							preview.BindIPWarnings = append(preview.BindIPWarnings, fmt.Sprintf("%s 绑定了源机 IP %s", extractNodeTag(bCfg), bindIP))
						}
					}
				}
			}
		}
	}
	for fn, cCfg := range currentConfigs {
		if _, exists := backupConfigs[fn]; !exists {
			preview.Removed = append(preview.Removed, extractNodeTag(cCfg))
		}
	}
	sort.Strings(preview.Added)
	sort.Strings(preview.Removed)
	sort.Strings(preview.Modified)
	preview.Message = fmt.Sprintf("备份含 %d 个节点（当前 %d 个）：新增 %d、变更 %d、将移除 %d",
		preview.BackupCount, preview.CurrentCount, len(preview.Added), len(preview.Modified), len(preview.Removed))
	if len(preview.BindIPWarnings) > 0 {
		preview.Message += fmt.Sprintf("；注意：检测到 %d 个绑定了源机 IP 的多IP节点", len(preview.BindIPWarnings))
	}
	return preview, nil
}

// MigrateBackup 明确将一个备份文件跨服务器迁移/克隆部署到 targetAlias。
func (s *Service) MigrateBackup(targetAlias string, backupPath string) CommandResult {
	targetAlias = strings.TrimSpace(targetAlias)
	if targetAlias == "" {
		return CommandResult{Success: false, ExitCode: -1, Message: "目标 VPS 不能为空"}
	}
	resolvedPath, err := s.resolveBackupPath(backupPath)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "备份路径无效: " + err.Error()}
	}
	content, err := s.ReadBackup(resolvedPath)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "读取备份内容失败: " + err.Error()}
	}
	_, _ = s.BackupNow(targetAlias)
	return s.ImportAllJSONAndDeploy(targetAlias, content)
}

func (s *Service) saveAndDeployNodeConfigs(alias string, configs, oldConfigs map[string]map[string]any, successMessage, failureMessage string) CommandResult {
	if err := s.saveNodeConfigMap(alias, configs); err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	result := s.UploadAllJSON(alias)
	if result.Success {
		result.Message = successMessage
		return result
	}
	if err := s.saveNodeConfigMap(alias, oldConfigs); err != nil {
		result.Message = failureMessage + "，本地回滚失败: " + err.Error()
		return result
	}
	rollback := s.UploadAllJSON(alias)
	result.Message = failureMessage + "，已恢复本地旧配置"
	if rollback.Success {
		result.Message += "，远程已回滚"
	} else {
		result.Message += "，远程回滚失败: " + rollback.Message
	}
	return result
}

func cloneNodeConfigMap(configs map[string]map[string]any) map[string]map[string]any {
	cloned := make(map[string]map[string]any, len(configs))
	for filename, config := range configs {
		cloned[filename] = config
	}
	return cloned
}

func (s *Service) RollbackLocalNodes(alias string, filenames []string) (OperationResult, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return OperationResult{Success: false, Message: "VPS 别名不能为空"}, nil
	}
	if len(filenames) == 0 {
		return OperationResult{Success: true, Message: "无须回滚"}, nil
	}
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return OperationResult{}, err
	}
	changed := false
	for _, fn := range filenames {
		fn = strings.ToLower(strings.TrimSpace(fn))
		if _, ok := configs[fn]; ok {
			delete(configs, fn)
			changed = true
		}
	}
	if changed {
		if err := s.saveNodeConfigMap(alias, configs); err != nil {
			return OperationResult{}, err
		}
	}
	return OperationResult{Success: true, Message: "本地未生效节点已清除"}, nil
}

func (s *Service) clearLocalNodesForVPS(alias string) (int, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return 0, errors.New("VPS 别名不能为空")
	}
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	existing, err := s.loadNodeConfigMap(alias)
	if err != nil || len(existing) == 0 {
		return 0, nil
	}
	count := len(existing)
	if err := s.saveNodeConfigMap(alias, map[string]map[string]any{}); err != nil {
		return 0, err
	}
	return count, nil
}

func (s *Service) reconcileLocalNodesWithRemote(alias string, remoteConfigs map[string]map[string]any) (int, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return 0, errors.New("VPS 别名不能为空")
	}
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	existing, err := s.loadNodeConfigMap(alias)
	if err != nil {
		existing = map[string]map[string]any{}
	}
	deletedCount := 0
	for fn := range existing {
		if _, ok := remoteConfigs[fn]; !ok {
			deletedCount++
		}
	}
	restoreLocalShareMetadata(remoteConfigs, existing)
	if err := s.saveNodeConfigMap(alias, remoteConfigs); err != nil {
		return 0, err
	}
	return deletedCount, nil
}

func (s *Service) DeleteBackup(path string) error {
	path, err := s.resolveBackupPath(path)
	if err != nil {
		return err
	}
	return os.Remove(path)
}
