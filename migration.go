package main

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"santianshell/internal/filedialog"
	nodemodecore "santianshell/internal/nodemode/core"
	"santianshell/internal/rdp"
	"santianshell/internal/remote"

	"golang.org/x/crypto/pbkdf2"
)

var (
	migrationMagicHeader = []byte("STSMIG01")
	unsafeKeyNamePattern = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
)

const (
	migrationFormatVersion    = 1
	migrationSaltSize         = 32
	migrationNonceSize        = 12
	migrationPBKDF2Iterations = 210000
	migrationKeyLength        = 32
	migrationMinPasswordRunes = 6
	migrationMaxPasswordRunes = 128
	maxMigrationArchiveSize   = 256 << 20
	maxBundledSSHKeyFileSize  = 512 << 10
)

type BundledSSHKeyFile struct {
	ID           string `json:"id"`
	OriginalPath string `json:"originalPath"`
	FileName     string `json:"fileName"`
	SHA256       string `json:"sha256"`
	Content      []byte `json:"content"`
}

type MigrationBundle struct {
	FormatVersion  int                           `json:"formatVersion"`
	AppVersion     string                        `json:"appVersion"`
	ExportedAt     string                        `json:"exportedAt"`
	ShellSettings  Settings                      `json:"shellSettings"`
	BundledSSHKeys []BundledSSHKeyFile           `json:"bundledSshKeys,omitempty"`
	NodeData       nodemodecore.PortableNodeData `json:"nodeData"`
}

type MigrationSummary struct {
	FilePath        string `json:"filePath"`
	SourceVersion   string `json:"sourceVersion"`
	ExportedAt      string `json:"exportedAt"`
	HostCount       int    `json:"hostCount"`
	CredentialCount int    `json:"credentialCount"`
	AIProviderCount int    `json:"aiProviderCount"`
	VPSCount        int    `json:"vpsCount"`
	NodeCount       int    `json:"nodeCount"`
	BackupCount     int    `json:"backupCount"`
	SSHKeyCount     int    `json:"sshKeyCount"`
}

func (a *App) setNodeDataMigrator(
	exporter func() (nodemodecore.PortableNodeData, error),
	importer func(nodemodecore.PortableNodeData, map[string]string) error,
	reconciler func([]string, []string) error,
) {
	a.mu.Lock()
	a.nodeDataExport = exporter
	a.nodeDataImport = importer
	a.nodeDataReconcile = reconciler
	a.mu.Unlock()
}

func validateMigrationPassword(password string) error {
	count := utf8.RuneCountInString(password)
	if count < migrationMinPasswordRunes {
		return fmt.Errorf("迁移密码长度至少为 %d 个字符", migrationMinPasswordRunes)
	}
	if count > migrationMaxPasswordRunes {
		return fmt.Errorf("迁移密码长度不能超过 %d 个字符", migrationMaxPasswordRunes)
	}
	return nil
}

func sealMigrationArchive(bundle MigrationBundle, password string) ([]byte, error) {
	if err := validateMigrationPassword(password); err != nil {
		return nil, err
	}
	rawJSON, err := json.Marshal(bundle)
	if err != nil {
		return nil, fmt.Errorf("序列化迁移数据失败: %w", err)
	}
	var gzBuf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gzBuf, gzip.DefaultCompression)
	if err != nil {
		return nil, fmt.Errorf("压缩迁移数据失败: %w", err)
	}
	if _, err := zw.Write(rawJSON); err != nil {
		_ = zw.Close()
		return nil, fmt.Errorf("压缩写入迁移数据失败: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("完成迁移数据压缩失败: %w", err)
	}

	salt := make([]byte, migrationSaltSize)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("生成加密盐值失败: %w", err)
	}
	nonce := make([]byte, migrationNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("生成加密随机数失败: %w", err)
	}

	key := pbkdf2.Key([]byte(password), salt, migrationPBKDF2Iterations, migrationKeyLength, sha256.New)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("初始化 AES-256 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 AES-256-GCM 失败: %w", err)
	}

	aad := make([]byte, 0, len(migrationMagicHeader)+len(salt))
	aad = append(aad, migrationMagicHeader...)
	aad = append(aad, salt...)

	ciphertext := gcm.Seal(nil, nonce, gzBuf.Bytes(), aad)
	out := make([]byte, 0, len(aad)+len(nonce)+len(ciphertext))
	out = append(out, aad...)
	out = append(out, nonce...)
	out = append(out, ciphertext...)
	return out, nil
}

func openMigrationArchive(archive []byte, password string) (MigrationBundle, error) {
	var bundle MigrationBundle
	if strings.TrimSpace(password) == "" {
		return bundle, errors.New("请输入迁移解密密码")
	}
	headerLen := len(migrationMagicHeader) + migrationSaltSize + migrationNonceSize
	if len(archive) <= headerLen || !bytes.Equal(archive[:len(migrationMagicHeader)], migrationMagicHeader) {
		return bundle, errors.New("不是有效的 SanTianShell 迁移备份文件（.stsbak）")
	}

	saltStart := len(migrationMagicHeader)
	nonceStart := saltStart + migrationSaltSize
	cipherStart := nonceStart + migrationNonceSize

	salt := archive[saltStart:nonceStart]
	nonce := archive[nonceStart:cipherStart]
	ciphertext := archive[cipherStart:]
	aad := archive[:nonceStart]

	key := pbkdf2.Key([]byte(password), salt, migrationPBKDF2Iterations, migrationKeyLength, sha256.New)
	block, err := aes.NewCipher(key)
	if err != nil {
		return bundle, fmt.Errorf("初始化 AES-256 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return bundle, fmt.Errorf("初始化 AES-256-GCM 失败: %w", err)
	}

	compressed, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return bundle, errors.New("迁移密码错误，或迁移备份文件已损坏")
	}

	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return bundle, fmt.Errorf("解压迁移数据失败: %w", err)
	}
	defer zr.Close()

	rawJSON, err := io.ReadAll(io.LimitReader(zr, maxMigrationArchiveSize))
	if err != nil {
		return bundle, fmt.Errorf("读取迁移内容失败: %w", err)
	}
	if err := json.Unmarshal(rawJSON, &bundle); err != nil {
		return bundle, fmt.Errorf("解析迁移内容失败: %w", err)
	}
	if bundle.FormatVersion != migrationFormatVersion {
		return bundle, fmt.Errorf("不支持的迁移包格式版本 (%d)，请先将当前软件更新到最新版", bundle.FormatVersion)
	}
	return bundle, nil
}

func collectBundledSSHKeys(keyPaths []string) []BundledSSHKeyFile {
	seenPaths := make(map[string]bool)
	var out []BundledSSHKeyFile
	for _, rawPath := range keyPaths {
		trimmed := strings.TrimSpace(rawPath)
		if trimmed == "" {
			continue
		}
		cleaned := filepath.Clean(trimmed)
		normKey := strings.ToLower(cleaned)
		if seenPaths[normKey] {
			continue
		}
		seenPaths[normKey] = true

		fi, err := os.Stat(cleaned)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > maxBundledSSHKeyFileSize {
			continue
		}
		content, err := os.ReadFile(cleaned)
		if err != nil || len(content) == 0 {
			continue
		}
		sum := sha256.Sum256(content)
		sumHex := hex.EncodeToString(sum[:])
		out = append(out, BundledSSHKeyFile{
			ID:           sumHex[:12],
			OriginalPath: trimmed,
			FileName:     filepath.Base(cleaned),
			SHA256:       sumHex,
			Content:      content,
		})
	}
	return out
}

func restoreBundledSSHKeys(keys []BundledSSHKeyFile, targetDir string) (map[string]string, int, error) {
	remap := make(map[string]string)
	if len(keys) == 0 {
		return remap, 0, nil
	}
	restoredCount := 0
	for _, k := range keys {
		orig := strings.TrimSpace(k.OriginalPath)
		if orig == "" || len(k.Content) == 0 {
			continue
		}
		// 若新电脑相同路径已存在完全一致（同 SHA256）的私钥文件，则直接沿用原路径
		if existing, err := os.ReadFile(orig); err == nil {
			sum := sha256.Sum256(existing)
			if strings.EqualFold(hex.EncodeToString(sum[:]), k.SHA256) {
				remap[orig] = orig
				restoredCount++
				continue
			}
		}
		if err := os.MkdirAll(targetDir, 0o700); err != nil {
			return nil, restoredCount, fmt.Errorf("创建私钥还原目录失败: %w", err)
		}
		safeBase := unsafeKeyNamePattern.ReplaceAllString(strings.TrimSpace(k.FileName), "_")
		if safeBase == "" || safeBase == "." || safeBase == ".." {
			safeBase = "id_key"
		}
		prefix := k.ID
		if len(prefix) > 12 {
			prefix = prefix[:12]
		}
		if prefix == "" && len(k.SHA256) >= 12 {
			prefix = k.SHA256[:12]
		}
		destPath := filepath.Join(targetDir, fmt.Sprintf("%s_%s", prefix, safeBase))
		tmpPath := destPath + ".tmp"
		if err := os.WriteFile(tmpPath, k.Content, 0o600); err != nil {
			return nil, restoredCount, fmt.Errorf("写入还原私钥 %s 失败: %w", safeBase, err)
		}
		if err := os.Rename(tmpPath, destPath); err != nil {
			_ = os.Remove(tmpPath)
			return nil, restoredCount, fmt.Errorf("保存还原私钥 %s 失败: %w", safeBase, err)
		}
		remap[orig] = destPath
		remap[filepath.Clean(orig)] = destPath
		restoredCount++
	}
	return remap, restoredCount, nil
}

func shanghaiNowRFC3339() string {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	return time.Now().In(loc).Format(time.RFC3339)
}

func (a *App) PickMigrationExportFile() (string, error) {
	if err := a.requireUnlocked(); err != nil {
		return "", err
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	defaultName := fmt.Sprintf("SanTianShell-全量迁移备份-%s.stsbak", time.Now().In(loc).Format("20060102-1504"))
	return filedialog.SaveFile(a.ctx, filedialog.SaveOptions{
		Title:           "导出 SanTianShell 全量迁移备份",
		DefaultFilename: defaultName,
		Filters: []filedialog.FileFilter{
			{DisplayName: "SanTianShell 加密迁移包 (*.stsbak)", Pattern: "*.stsbak"},
		},
	})
}

func (a *App) PickMigrationImportFile() (string, error) {
	if err := a.requireUnlocked(); err != nil {
		return "", err
	}
	return filedialog.OpenFile(a.ctx, filedialog.OpenOptions{
		Title: "选择要导入的 SanTianShell 全量迁移备份",
		Filters: []filedialog.FileFilter{
			{DisplayName: "SanTianShell 加密迁移包 (*.stsbak)", Pattern: "*.stsbak"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
}

func (a *App) ExportMigrationArchive(destPath string, migrationPassword string, securityPassword string) (MigrationSummary, error) {
	if err := a.requireUnlocked(); err != nil {
		return MigrationSummary{}, err
	}
	destPath = strings.TrimSpace(destPath)
	if destPath == "" {
		return MigrationSummary{}, errors.New("未指定迁移包保存路径")
	}
	if !strings.HasSuffix(strings.ToLower(destPath), ".stsbak") {
		destPath += ".stsbak"
	}
	if err := validateMigrationPassword(migrationPassword); err != nil {
		return MigrationSummary{}, err
	}

	a.mu.Lock()
	if !a.unlocked {
		a.mu.Unlock()
		return MigrationSummary{}, errors.New("软件已锁定，请先解锁")
	}
	if a.settings.ProtectExport && a.settings.SecurityHash != "" {
		if strings.TrimSpace(securityPassword) == "" {
			a.mu.Unlock()
			return MigrationSummary{}, errors.New("已启用导出保护，请输入软件密保密码")
		}
		verified := a.verifySecurityPasswordLocked(securityPassword, false)
		if !verified.Success {
			a.mu.Unlock()
			return MigrationSummary{}, errors.New(verified.Message)
		}
	}
	shellSnap := cloneSettings(a.settings)
	exporter := a.nodeDataExport
	a.mu.Unlock()

	filteredHosts := make([]remote.Host, 0, len(shellSnap.Hosts))
	var keyPaths []string
	for _, h := range shellSnap.Hosts {
		if h.Temporary {
			continue
		}
		filteredHosts = append(filteredHosts, h)
		if strings.TrimSpace(h.KeyPath) != "" {
			keyPaths = append(keyPaths, h.KeyPath)
		}
	}
	shellSnap.Hosts = filteredHosts

	var nodeData nodemodecore.PortableNodeData
	if exporter != nil {
		var err error
		nodeData, err = exporter()
		if err != nil {
			return MigrationSummary{}, fmt.Errorf("导出节点模式数据失败: %w", err)
		}
	}
	for _, v := range nodeData.VPSList {
		if strings.TrimSpace(v.KeyPath) != "" {
			keyPaths = append(keyPaths, v.KeyPath)
		}
	}

	bundledKeys := collectBundledSSHKeys(keyPaths)
	exportedAt := shanghaiNowRFC3339()
	bundle := MigrationBundle{
		FormatVersion:  migrationFormatVersion,
		AppVersion:     appVersion,
		ExportedAt:     exportedAt,
		ShellSettings:  shellSnap,
		BundledSSHKeys: bundledKeys,
		NodeData:       nodeData,
	}

	sealed, err := sealMigrationArchive(bundle, migrationPassword)
	if err != nil {
		return MigrationSummary{}, err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return MigrationSummary{}, fmt.Errorf("创建导出目录失败: %w", err)
	}
	tmpPath := destPath + ".tmp"
	if err := os.WriteFile(tmpPath, sealed, 0o600); err != nil {
		return MigrationSummary{}, fmt.Errorf("写入迁移包失败: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return MigrationSummary{}, fmt.Errorf("保存迁移包失败: %w", err)
	}

	activeHosts := 0
	for _, h := range shellSnap.Hosts {
		if !h.Deleted {
			activeHosts++
		}
	}
	return MigrationSummary{
		FilePath:        destPath,
		SourceVersion:   appVersion,
		ExportedAt:      exportedAt,
		HostCount:       activeHosts,
		CredentialCount: len(shellSnap.Credentials),
		AIProviderCount: len(shellSnap.AIProviders),
		VPSCount:        len(nodeData.VPSList),
		NodeCount:       nodemodecore.CountNodesInSBConfigRaw(nodeData.SBConfigRaw),
		BackupCount:     len(nodeData.Backups),
		SSHKeyCount:     len(bundledKeys),
	}, nil
}

func (a *App) closeActiveSessionsForMigration() {
	a.mu.Lock()
	shells := make([]*remote.Shell, 0, len(a.shells))
	for _, sh := range a.shells {
		if sh != nil {
			shells = append(shells, sh)
		}
	}
	clear(a.shells)
	rdpList := make([]*rdp.Session, 0, len(a.rdpSessions))
	for _, sess := range a.rdpSessions {
		if sess != nil {
			rdpList = append(rdpList, sess)
		}
	}
	clear(a.rdpSessions)
	clear(a.rdpSessionHosts)
	clear(a.rdpSessionJumps)
	clear(a.rdpSessionClosing)
	clear(a.temporaryHosts)
	clear(a.transientPasswords)
	a.mu.Unlock()

	a.closeAllSSHSessionLogs()
	a.closeAllPortForwards()
	for _, sh := range shells {
		sh.Close()
	}
	for _, sess := range rdpList {
		_ = sess.Close()
	}
	if a.connections != nil {
		a.connections.CloseAll()
	}
}

func (a *App) migrationSSHKeysDir() string {
	a.mu.RLock()
	custom := a.sshKeysRestoreDir
	a.mu.RUnlock()
	if strings.TrimSpace(custom) != "" {
		return custom
	}
	return filepath.Join(appDataPath(), "ssh-keys")
}

func (a *App) ImportMigrationArchive(srcPath string, migrationPassword string) (MigrationSummary, error) {
	if err := a.requireUnlocked(); err != nil {
		return MigrationSummary{}, err
	}
	srcPath = strings.TrimSpace(srcPath)
	if srcPath == "" {
		return MigrationSummary{}, errors.New("未选择迁移备份文件")
	}
	fi, err := os.Stat(srcPath)
	if err != nil {
		return MigrationSummary{}, fmt.Errorf("无法读取迁移备份文件: %w", err)
	}
	if fi.Size() > maxMigrationArchiveSize {
		return MigrationSummary{}, errors.New("迁移备份文件体积超出上限 (256 MB)")
	}
	rawArchive, err := os.ReadFile(srcPath)
	if err != nil {
		return MigrationSummary{}, fmt.Errorf("读取迁移备份文件失败: %w", err)
	}

	// 1. 先在内存中完整解密校验，密码错误或文件损坏时绝不触碰本机现有数据
	bundle, err := openMigrationArchive(rawArchive, migrationPassword)
	if err != nil {
		return MigrationSummary{}, err
	}

	// 2. 为当前电脑已有 settings.dat 留存导入前安全快照
	settingsPath := filepath.Join(appDataPath(), "settings.dat")
	if existing, readErr := os.ReadFile(settingsPath); readErr == nil && len(existing) > 0 {
		_ = os.WriteFile(settingsPath+".pre-import.bak", existing, 0o600)
	}

	// 3. 还原打包的外部 SSH 私钥文件并重映射新电脑路径
	keyPathRemap, restoredKeys, err := restoreBundledSSHKeys(bundle.BundledSSHKeys, a.migrationSSHKeysDir())
	if err != nil {
		return MigrationSummary{}, err
	}

	restoredSettings := cloneSettings(bundle.ShellSettings)
	for i := range restoredSettings.Hosts {
		restoredSettings.Hosts[i].Temporary = false
		kp := strings.TrimSpace(restoredSettings.Hosts[i].KeyPath)
		if kp != "" {
			if mapped, ok := keyPathRemap[kp]; ok && mapped != "" {
				restoredSettings.Hosts[i].KeyPath = mapped
			} else if mappedClean, ok2 := keyPathRemap[filepath.Clean(kp)]; ok2 && mappedClean != "" {
				restoredSettings.Hosts[i].KeyPath = mappedClean
			}
		}
	}
	if restoredSettings.Theme != "light" && restoredSettings.Theme != "dark" {
		restoredSettings.Theme = "dark"
	}
	dlDir := strings.TrimSpace(restoredSettings.DownloadDirectory)
	if dlDir == "" {
		restoredSettings.DownloadDirectory = defaultDownloadDirectory()
	} else if info, statErr := os.Stat(dlDir); statErr != nil || !info.IsDir() {
		restoredSettings.DownloadDirectory = defaultDownloadDirectory()
	}

	// 4. 安全断开当前活跃会话，用新电脑的 DPAPI 重新加密写入 settings.dat 与节点模式全量数据
	a.closeActiveSessionsForMigration()

	a.mu.Lock()
	if err := a.commitSettingsLocked(restoredSettings); err != nil {
		a.mu.Unlock()
		return MigrationSummary{}, fmt.Errorf("还原全局与主机配置失败: %w", err)
	}
	a.unlocked = true
	a.securityFailures = 0
	a.securityBlockedUntil = time.Time{}
	importer := a.nodeDataImport
	reconciler := a.nodeDataReconcile
	a.mu.Unlock()

	_ = setAutoStart(restoredSettings.AutoStart)

	if importer != nil {
		if err := importer(bundle.NodeData, keyPathRemap); err != nil {
			return MigrationSummary{}, fmt.Errorf("还原节点模式数据失败: %w", err)
		}
	}
	if reconciler != nil {
		hostIDs, aliases := a.activeNodeHosts()
		_ = reconciler(hostIDs, aliases)
	}

	activeHosts := 0
	for _, h := range restoredSettings.Hosts {
		if !h.Deleted {
			activeHosts++
		}
	}
	return MigrationSummary{
		FilePath:        srcPath,
		SourceVersion:   bundle.AppVersion,
		ExportedAt:      bundle.ExportedAt,
		HostCount:       activeHosts,
		CredentialCount: len(restoredSettings.Credentials),
		AIProviderCount: len(restoredSettings.AIProviders),
		VPSCount:        len(bundle.NodeData.VPSList),
		NodeCount:       nodemodecore.CountNodesInSBConfigRaw(bundle.NodeData.SBConfigRaw),
		BackupCount:     len(bundle.NodeData.Backups),
		SSHKeyCount:     restoredKeys,
	}, nil
}
