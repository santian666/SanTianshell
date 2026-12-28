package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	nodemodecore "santianshell/internal/nodemode/core"
	"santianshell/internal/remote"
)

type memorySettingsSaver struct {
	saved Settings
}

func (m *memorySettingsSaver) Save(v any) error {
	if s, ok := v.(Settings); ok {
		m.saved = cloneSettings(s)
	}
	return nil
}

func TestFullCrossMachineMigration1To1RoundTrip(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// 1) 在模拟“旧电脑 A”上准备外部 SSH 私钥文件、Shell 全量配置与节点模式全量配置（含 DPAPI 加密数据与 SQLite 数据）
	oldKeyPath := filepath.Join(srcDir, "old_user_ssh", "id_ed25519")
	if err := os.MkdirAll(filepath.Dir(oldKeyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	fakePrivateKey := []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAA=\n-----END OPENSSH PRIVATE KEY-----\n")
	if err := os.WriteFile(oldKeyPath, fakePrivateKey, 0o600); err != nil {
		t.Fatal(err)
	}

	srcNodeDir := filepath.Join(srcDir, "node-mode")
	srcNodeSvc := nodemodecore.NewServiceWithDataDir(srcNodeDir)
	if err := srcNodeSvc.SaveVPS(nodemodecore.VPS{
		ID:       "HZ德国",
		HostID:   "host-hz",
		Alias:    "HZ德国",
		Address:  "78.46.239.97",
		Port:     22,
		Username: "root",
		KeyPath:  oldKeyPath,
	}); err != nil {
		t.Fatal(err)
	}

	// 写入 sbconfig.json 与历史备份 bk/
	sbJSON := []byte(`{"HZ德国":{"nodes_configs":{"n1.json":{"inbounds":[{"type":"anytls","listen_port":20247,"tag":"N1"}],"outbounds":[{"type":"socks","server":"149.102.33.88","server_port":8536,"username":"u1","password":"p1"}]}}}}`)
	if err := os.WriteFile(filepath.Join(srcNodeDir, "sbconfig.json"), sbJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	bkFile := filepath.Join(srcNodeDir, "bk", "HZ德国", "~HZ德国_20261228_all.json")
	if err := os.MkdirAll(filepath.Dir(bkFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bkFile, []byte(`{"inbounds":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 写入中转设置（底层走 DPAPI 加密存储）
	if _, err := srcNodeSvc.SaveMiddleSettings(nodemodecore.MiddleSettings{
		RelayURL:     "https://ny.yixuncloud.com/",
		Username:     "8ge",
		Password:     "relay-super-secret",
		EntryID:      "145",
		MiddleDomain: "ss.tiktokvideo.io",
	}); err != nil {
		t.Fatal(err)
	}

	// 写入 SQLite 连接记录与规则组（连接密码走 DPAPI 列加密）
	if _, err := srcNodeSvc.ImportNodeConnections("149.102.33.88:8536:u1:conn-dpapi-secret\t2027-06-01\t德国住宅\tDE"); err != nil {
		t.Fatalf("ImportNodeConnections failed: %v", err)
	}
	if err := srcNodeSvc.SaveRuleGroup(nodemodecore.RuleGroup{
		Name:        "TikTok分流",
		Description: "定制分流规则",
		Rules:       []string{"domain:tiktok.com"},
	}); err != nil {
		t.Fatalf("SaveRuleGroup failed: %v", err)
	}

	secHash, secSalt, err := newSecurityPassword("SecPass123!")
	if err != nil {
		t.Fatal(err)
	}

	srcStore := &memorySettingsSaver{}
	srcApp := &App{
		store:    srcStore,
		unlocked: true,
		settings: Settings{
			Theme:             "dark",
			ProxyMode:         "host",
			DownloadDirectory: filepath.Join(srcDir, "NonExistentOnNewPC"),
			AIPresetPrompt:    "总是使用简洁中文",
			Groups:            []string{"中转", "德国"},
			SecurityHash:      secHash,
			SecuritySalt:      secSalt,
			LockOnStartup:     false,
			ProtectExport:     true,
			Hosts: []remote.Host{
				{
					ID:            "host-hz",
					Name:          "HZ德国",
					Group:         "德国",
					VPSAlias:      "HZ德国",
					Address:       "78.46.239.97",
					Port:          22,
					Protocol:      "ssh",
					AuthType:      "key",
					Username:      "root",
					Password:      "ssh-root-secret",
					KeyPath:       oldKeyPath,
					KeyPassphrase: "key-passphrase-secret",
					ProxyHost:     "127.0.0.1",
					ProxyPort:     10808,
					ProxyPassword: "socks-proxy-secret",
					HostKey:       "SHA256:g4DFSvn38Bq9XecEx1Fsm4h6CnUp0h3hK+eed02LdEA",
				},
				{
					ID:        "temp-1",
					Name:      "临时连接",
					Address:   "1.2.3.4",
					Temporary: true,
				},
			},
			Credentials: []Credential{
				{
					ID:       "cred-1",
					Name:     "通用Root",
					Type:     "password",
					Password: "vault-top-secret",
				},
			},
			AIProviders: []AIConfig{
				{
					ID:       "ai-1",
					Name:     "DeepSeek",
					Endpoint: "https://api.deepseek.com/v1",
					APIKey:   "sk-live-ai-secret-key",
					Model:    "deepseek-chat",
					Mode:     "review",
				},
			},
			CurrentProviderID: "ai-1",
			QuickCommands: []QuickCommand{
				{ID: "qc-1", Name: "查BBR", Command: "sysctl net.ipv4.tcp_congestion_control"},
			},
		},
	}
	srcApp.setNodeDataMigrator(
		srcNodeSvc.ExportPortableData,
		srcNodeSvc.ImportPortableData,
		nil,
	)

	archivePath := filepath.Join(t.TempDir(), "migration.stsbak")

	// 2) 开启导出保护时，未提供软件密保必须拒绝导出
	if _, err := srcApp.ExportMigrationArchive(archivePath, "MigratePass#2026", ""); err == nil {
		t.Fatal("expected export without security password to be rejected when ProtectExport=true")
	}

	// 3) 正确提供密保与迁移密码，成功导出加密 .stsbak，且文件中绝不包含任何明文密码
	expSummary, err := srcApp.ExportMigrationArchive(archivePath, "MigratePass#2026", "SecPass123!")
	if err != nil {
		t.Fatalf("ExportMigrationArchive failed: %v", err)
	}
	if expSummary.HostCount != 1 || expSummary.NodeCount != 1 || expSummary.BackupCount != 1 || expSummary.SSHKeyCount != 1 {
		t.Fatalf("unexpected export summary: %+v", expSummary)
	}
	rawArchive, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"ssh-root-secret", "vault-top-secret", "sk-live-ai-secret-key", "relay-super-secret", "conn-dpapi-secret", "BEGIN OPENSSH PRIVATE KEY"} {
		if bytes.Contains(rawArchive, []byte(secret)) {
			t.Fatalf("encrypted .stsbak leaked plaintext secret %q", secret)
		}
	}

	// 模拟原电脑上的私钥文件不存在于“新电脑 B”（删除原路径文件以模拟换了新电脑）
	_ = os.Remove(oldKeyPath)

	// 4) 在“新电脑 B”上先用错误迁移密码测试：必须拒绝且不污染新电脑现有数据
	dstNodeDir := filepath.Join(dstDir, "node-mode")
	dstNodeSvc := nodemodecore.NewServiceWithDataDir(dstNodeDir)
	dstStore := &memorySettingsSaver{}
	dstApp := &App{
		store:             dstStore,
		unlocked:          true,
		sshKeysRestoreDir: filepath.Join(dstDir, "restored-ssh-keys"),
		settings:          defaultSettings(),
	}
	dstApp.setNodeDataMigrator(
		dstNodeSvc.ExportPortableData,
		dstNodeSvc.ImportPortableData,
		nil,
	)

	if _, err := dstApp.ImportMigrationArchive(archivePath, "WrongPassword123"); err == nil {
		t.Fatal("expected wrong migration password to fail")
	}
	if len(dstApp.settings.Hosts) != 0 {
		t.Fatal("failed import must not mutate target settings")
	}

	// 5) 在“新电脑 B”上输入正确迁移密码，执行 1:1 完整还原
	impSummary, err := dstApp.ImportMigrationArchive(archivePath, "MigratePass#2026")
	if err != nil {
		t.Fatalf("ImportMigrationArchive failed: %v", err)
	}
	if impSummary.HostCount != 1 || impSummary.NodeCount != 1 || impSummary.BackupCount != 1 || impSummary.SSHKeyCount != 1 {
		t.Fatalf("unexpected import summary: %+v", impSummary)
	}

	// 校验 Shell 主机、密码、凭证库、AI Key、快捷命令、外部私钥重映射
	if len(dstStore.saved.Hosts) != 1 {
		t.Fatalf("expected 1 non-temporary host restored, got %d", len(dstStore.saved.Hosts))
	}
	restoredHost := dstStore.saved.Hosts[0]
	if restoredHost.Password != "ssh-root-secret" || restoredHost.ProxyPassword != "socks-proxy-secret" || restoredHost.KeyPassphrase != "key-passphrase-secret" {
		t.Fatalf("host secrets not restored 1:1: %+v", restoredHost)
	}
	if restoredHost.KeyPath == oldKeyPath || !strings.HasPrefix(restoredHost.KeyPath, filepath.Join(dstDir, "restored-ssh-keys")) {
		t.Fatalf("expected external SSH key path remapped into restored-ssh-keys, got %q", restoredHost.KeyPath)
	}
	restoredKeyBytes, err := os.ReadFile(restoredHost.KeyPath)
	if err != nil || !bytes.Equal(restoredKeyBytes, fakePrivateKey) {
		t.Fatalf("restored SSH private key content mismatch: err=%v", err)
	}
	if len(dstStore.saved.Credentials) != 1 || dstStore.saved.Credentials[0].Password != "vault-top-secret" {
		t.Fatalf("credentials not restored 1:1: %+v", dstStore.saved.Credentials)
	}
	if len(dstStore.saved.AIProviders) != 1 || dstStore.saved.AIProviders[0].APIKey != "sk-live-ai-secret-key" {
		t.Fatalf("AI providers not restored 1:1: %+v", dstStore.saved.AIProviders)
	}
	if len(dstStore.saved.QuickCommands) != 1 || dstStore.saved.AIPresetPrompt != "总是使用简洁中文" {
		t.Fatalf("quick commands or AI prompt not restored")
	}

	// 校验节点模式：中转历史（DPAPI 重加密后可正常读取）、节点列表、历史备份、SQLite 连接密码与规则组
	restoredMiddle, err := dstNodeSvc.GetMiddleSettingsHistory()
	if err != nil {
		t.Fatalf("GetMiddleSettingsHistory after restore failed: %v", err)
	}
	if restoredMiddle.Current.Password != "relay-super-secret" || restoredMiddle.Current.EntryID != "145" {
		t.Fatalf("middle settings not restored 1:1: %+v", restoredMiddle)
	}
	nodes, err := dstNodeSvc.GetNodes("")
	if err != nil || len(nodes) != 1 || nodes[0].OutboundIP != "149.102.33.88" {
		t.Fatalf("nodes not restored 1:1: err=%v nodes=%+v", err, nodes)
	}
	backups, err := dstNodeSvc.GetBackups("")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups not restored 1:1: err=%v backups=%+v", err, backups)
	}
	conns, err := dstNodeSvc.SearchNodeConnections("149.102.33.88", 10)
	if err != nil || len(conns) != 1 || conns[0].Password != "conn-dpapi-secret" {
		t.Fatalf("SQLite DPAPI node connections not restored 1:1: err=%v conns=%+v", err, conns)
	}
	rules, err := dstNodeSvc.GetRuleGroups()
	if err != nil {
		t.Fatalf("GetRuleGroups failed: %v", err)
	}
	foundRule := false
	for _, rg := range rules {
		if rg.Name == "TikTok分流" {
			foundRule = true
		}
	}
	if !foundRule {
		t.Fatalf("SQLite rule group not restored: %+v", rules)
	}
}
