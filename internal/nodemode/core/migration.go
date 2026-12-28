package core

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxPortableBackupFileSize = 32 << 20

type PortableBackupFile struct {
	RelPath     string `json:"relPath"`
	ModTimeUnix int64  `json:"modTimeUnix"`
	Content     []byte `json:"content"`
}

type PortableAppSetting struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	UpdatedAt string `json:"updatedAt"`
}

type PortableHealthRow struct {
	VPSAlias      string `json:"vpsAlias"`
	VPSIP         string `json:"vpsIp"`
	NodeGroup     string `json:"nodeGroup"`
	NodeTag       string `json:"nodeTag"`
	Filename      string `json:"filename"`
	InboundPort   int    `json:"inboundPort"`
	FailCount     int    `json:"failCount"`
	LastStatus    string `json:"lastStatus"`
	LastMessage   string `json:"lastMessage"`
	LastCheckedAt string `json:"lastCheckedAt"`
}

type PortableNodeConnectionRow struct {
	IP            string `json:"ip"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	RenewalDate   string `json:"renewalDate"`
	Remark        string `json:"remark"`
	Country       string `json:"country"`
	ConnectionStr string `json:"connectionStr"`
	CreatedAt     string `json:"createdAt"`
}

type PortableRouteRuleGroupRow struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Rules       string `json:"rules"`
	Builtin     int    `json:"builtin"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type PortableNodeRuleMappingRow struct {
	NodeTag       string `json:"nodeTag"`
	RuleGroupName string `json:"ruleGroupName"`
	CreatedAt     string `json:"createdAt"`
}

type PortableNodeRecordRow struct {
	Country     string `json:"country"`
	Quantity    int    `json:"quantity"`
	CreatedDate string `json:"createdDate"`
	RenewalDate string `json:"renewalDate"`
	Remark      string `json:"remark"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type PortableDeletedRecordRow struct {
	VPSAlias    string `json:"vpsAlias"`
	VPSIP       string `json:"vpsIp"`
	NodeGroup   string `json:"nodeGroup"`
	NodeTag     string `json:"nodeTag"`
	Filename    string `json:"filename"`
	InboundPort int    `json:"inboundPort"`
	ConfigJSON  string `json:"configJson"`
	DeletedAt   string `json:"deletedAt"`
}

type PortableNodeDatabase struct {
	AppSettings      []PortableAppSetting         `json:"appSettings,omitempty"`
	HealthStatus     []PortableHealthRow          `json:"healthStatus,omitempty"`
	NodeConnections  []PortableNodeConnectionRow  `json:"nodeConnections,omitempty"`
	RouteRuleGroups  []PortableRouteRuleGroupRow  `json:"routeRuleGroups,omitempty"`
	NodeRuleMappings []PortableNodeRuleMappingRow `json:"nodeRuleMappings,omitempty"`
	NodeRecords      []PortableNodeRecordRow      `json:"nodeRecords,omitempty"`
	DeletedRecords   []PortableDeletedRecordRow   `json:"deletedRecords,omitempty"`
}

type PortableNodeData struct {
	VPSList          []VPS                 `json:"vpsList,omitempty"`
	SBConfigRaw      []byte                `json:"sbConfigRaw,omitempty"`
	HasMiddleHistory bool                  `json:"hasMiddleHistory"`
	MiddleHistory    MiddleSettingsHistory `json:"middleHistory"`
	Backups          []PortableBackupFile  `json:"backups,omitempty"`
	Database         PortableNodeDatabase  `json:"database"`
}

func CountNodesInSBConfigRaw(raw []byte) int {
	if len(bytes.TrimSpace(raw)) == 0 {
		return 0
	}
	var root map[string]struct {
		NodesConfigs map[string]json.RawMessage `json:"nodes_configs"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return 0
	}
	total := 0
	for _, entry := range root {
		total += len(entry.NodesConfigs)
	}
	return total
}

func (s *Service) ExportPortableData() (PortableNodeData, error) {
	if s == nil {
		return PortableNodeData{}, errors.New("节点服务未初始化")
	}
	var out PortableNodeData

	s.vpsMu.RLock()
	vpsList, err := s.loadVPSListUnlocked()
	s.vpsMu.RUnlock()
	if err != nil {
		return out, err
	}
	out.VPSList = vpsList

	s.nodeConfigMu.RLock()
	sbBytes, sbErr := os.ReadFile(filepath.Join(s.dataDir, "sbconfig.json"))
	s.nodeConfigMu.RUnlock()
	if sbErr == nil && len(sbBytes) > 0 {
		out.SBConfigRaw = sbBytes
	} else if sbErr != nil && !os.IsNotExist(sbErr) {
		return out, fmt.Errorf("读取 sbconfig.json 失败: %w", sbErr)
	}

	s.middleSettingsMu.Lock()
	middleHist, midErr := s.exportMiddleHistoryFallbackLocked()
	s.middleSettingsMu.Unlock()
	if midErr == nil && (middleHist.Current.RelayURL != "" || middleHist.Current.Username != "" || len(middleHist.RelayURLs) > 0 || len(middleHist.Accounts) > 0) {
		out.HasMiddleHistory = true
		out.MiddleHistory = middleHist
	}

	bkRoot := filepath.Join(s.dataDir, "bk")
	if info, statErr := os.Stat(bkRoot); statErr == nil && info.IsDir() {
		_ = filepath.WalkDir(bkRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			fi, fiErr := d.Info()
			if fiErr != nil || !fi.Mode().IsRegular() || fi.Size() > maxPortableBackupFileSize {
				return nil
			}
			rel, relErr := filepath.Rel(bkRoot, path)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				return nil
			}
			content, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			out.Backups = append(out.Backups, PortableBackupFile{
				RelPath:     filepath.ToSlash(rel),
				ModTimeUnix: fi.ModTime().Unix(),
				Content:     content,
			})
			return nil
		})
	}

	dbData, dbErr := s.exportPortableDatabase()
	if dbErr != nil {
		return out, dbErr
	}
	out.Database = dbData
	return out, nil
}

func (s *Service) exportMiddleHistoryFallbackLocked() (MiddleSettingsHistory, error) {
	hist, err := s.getMiddleSettingsHistoryLocked()
	if err == nil && (hist.Current.RelayURL != "" || len(hist.RelayURLs) > 0 || len(hist.Accounts) > 0) {
		return hist, nil
	}
	legacyPath := filepath.Join(s.dataDir, "middle_settings.dat")
	data, readErr := os.ReadFile(legacyPath)
	if readErr != nil {
		return hist, err
	}
	if len(data) <= len(middleSettingsFileMagic) || string(data[:len(middleSettingsFileMagic)]) != string(middleSettingsFileMagic) {
		return hist, nil
	}
	plain, decErr := unprotectMiddleSettings(data[len(middleSettingsFileMagic):])
	if decErr != nil {
		return hist, nil
	}
	var legacyHist MiddleSettingsHistory
	if json.Unmarshal(plain, &legacyHist) == nil {
		return legacyHist, nil
	}
	return hist, nil
}

func (s *Service) exportPortableDatabase() (PortableNodeDatabase, error) {
	var out PortableNodeDatabase
	dbPath := filepath.Join(s.dataDir, "sb_admin.db")
	s.dbMu.Lock()
	hasShared := s.sharedDB != nil
	s.dbMu.Unlock()
	if !hasShared {
		if _, err := os.Stat(dbPath); os.IsNotExist(err) {
			return out, nil
		}
	}

	db, release, err := s.acquireDB()
	if err != nil {
		return out, fmt.Errorf("打开节点数据库失败: %w", err)
	}
	defer release()

	if rows, qErr := db.Query(`SELECT key, COALESCE(value,''), COALESCE(CAST(updated_at AS TEXT),'') FROM app_settings ORDER BY key`); qErr == nil {
		for rows.Next() {
			var r PortableAppSetting
			if rows.Scan(&r.Key, &r.Value, &r.UpdatedAt) == nil {
				out.AppSettings = append(out.AppSettings, r)
			}
		}
		_ = rows.Close()
	}

	if rows, qErr := db.Query(`SELECT COALESCE(vps_alias,''), COALESCE(vps_ip,''), COALESCE(node_group,''), COALESCE(node_tag,''), COALESCE(filename,''), COALESCE(inbound_port,0), COALESCE(fail_count,0), COALESCE(last_status,''), COALESCE(last_message,''), COALESCE(CAST(last_checked_at AS TEXT),'') FROM health_status ORDER BY id`); qErr == nil {
		for rows.Next() {
			var r PortableHealthRow
			if rows.Scan(&r.VPSAlias, &r.VPSIP, &r.NodeGroup, &r.NodeTag, &r.Filename, &r.InboundPort, &r.FailCount, &r.LastStatus, &r.LastMessage, &r.LastCheckedAt) == nil {
				out.HealthStatus = append(out.HealthStatus, r)
			}
		}
		_ = rows.Close()
	}

	if rows, qErr := db.Query(`SELECT ip, port, COALESCE(username,''), COALESCE(password,''), COALESCE(CAST(renewal_date AS TEXT),''), COALESCE(remark,''), COALESCE(country,''), COALESCE(connection_str,''), COALESCE(CAST(created_at AS TEXT),'') FROM node_connection_records ORDER BY id`); qErr == nil {
		for rows.Next() {
			var r PortableNodeConnectionRow
			if rows.Scan(&r.IP, &r.Port, &r.Username, &r.Password, &r.RenewalDate, &r.Remark, &r.Country, &r.ConnectionStr, &r.CreatedAt) == nil {
				r.Password = unprotectDBSecret(r.Password)
				r.ConnectionStr = unprotectDBSecret(r.ConnectionStr)
				out.NodeConnections = append(out.NodeConnections, r)
			}
		}
		_ = rows.Close()
	}

	if rows, qErr := db.Query(`SELECT name, COALESCE(description,''), rules, COALESCE(builtin,0), COALESCE(CAST(created_at AS TEXT),''), COALESCE(CAST(updated_at AS TEXT),'') FROM route_rule_groups ORDER BY id`); qErr == nil {
		for rows.Next() {
			var r PortableRouteRuleGroupRow
			if rows.Scan(&r.Name, &r.Description, &r.Rules, &r.Builtin, &r.CreatedAt, &r.UpdatedAt) == nil {
				out.RouteRuleGroups = append(out.RouteRuleGroups, r)
			}
		}
		_ = rows.Close()
	}

	if rows, qErr := db.Query(`SELECT node_tag, rule_group_name, COALESCE(CAST(created_at AS TEXT),'') FROM node_rule_mappings ORDER BY id`); qErr == nil {
		for rows.Next() {
			var r PortableNodeRuleMappingRow
			if rows.Scan(&r.NodeTag, &r.RuleGroupName, &r.CreatedAt) == nil {
				out.NodeRuleMappings = append(out.NodeRuleMappings, r)
			}
		}
		_ = rows.Close()
	}

	if rows, qErr := db.Query(`SELECT country, COALESCE(quantity,1), COALESCE(CAST(created_date AS TEXT),''), COALESCE(CAST(renewal_date AS TEXT),''), COALESCE(remark,''), COALESCE(CAST(created_at AS TEXT),''), COALESCE(CAST(updated_at AS TEXT),'') FROM node_records ORDER BY id`); qErr == nil {
		for rows.Next() {
			var r PortableNodeRecordRow
			if rows.Scan(&r.Country, &r.Quantity, &r.CreatedDate, &r.RenewalDate, &r.Remark, &r.CreatedAt, &r.UpdatedAt) == nil {
				out.NodeRecords = append(out.NodeRecords, r)
			}
		}
		_ = rows.Close()
	}

	if rows, qErr := db.Query(`SELECT COALESCE(vps_alias,''), COALESCE(vps_ip,''), COALESCE(node_group,''), COALESCE(node_tag,''), COALESCE(filename,''), COALESCE(inbound_port,0), COALESCE(config_json,''), COALESCE(CAST(deleted_at AS TEXT),'') FROM deleted_records ORDER BY id`); qErr == nil {
		for rows.Next() {
			var r PortableDeletedRecordRow
			if rows.Scan(&r.VPSAlias, &r.VPSIP, &r.NodeGroup, &r.NodeTag, &r.Filename, &r.InboundPort, &r.ConfigJSON, &r.DeletedAt) == nil {
				r.ConfigJSON = unprotectDBSecret(r.ConfigJSON)
				out.DeletedRecords = append(out.DeletedRecords, r)
			}
		}
		_ = rows.Close()
	}

	return out, nil
}

func (s *Service) ImportPortableData(data PortableNodeData, keyPathRemap map[string]string) error {
	if s == nil {
		return errors.New("节点服务未初始化")
	}
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return fmt.Errorf("创建节点数据目录失败: %w", err)
	}

	// 导入前为本机已有文件留存安全备份
	for _, name := range []string{"ssh.json", "sbconfig.json"} {
		src := filepath.Join(s.dataDir, name)
		if existing, err := os.ReadFile(src); err == nil && len(existing) > 0 {
			_ = writeBytesAtomic(src+".pre-import.bak", existing, 0o600)
		}
	}

	vpsCopy := make([]VPS, len(data.VPSList))
	copy(vpsCopy, data.VPSList)
	for i := range vpsCopy {
		if mapped, ok := keyPathRemap[strings.TrimSpace(vpsCopy[i].KeyPath)]; ok && mapped != "" {
			vpsCopy[i].KeyPath = mapped
		}
		if s.externalCredentials {
			vpsCopy[i].Password = ""
			vpsCopy[i].ProxyPassword = ""
		}
	}
	s.vpsMu.Lock()
	err := writeJSON(s.sshPath(), vpsCopy)
	s.vpsMu.Unlock()
	if err != nil {
		return fmt.Errorf("还原 ssh.json 失败: %w", err)
	}

	s.nodeConfigMu.Lock()
	sbPath := filepath.Join(s.dataDir, "sbconfig.json")
	if len(data.SBConfigRaw) > 0 {
		err = writeBytesAtomic(sbPath, data.SBConfigRaw, 0o600)
	} else {
		_ = os.Remove(sbPath)
		err = nil
	}
	s.nodeConfigMu.Unlock()
	if err != nil {
		return fmt.Errorf("还原 sbconfig.json 失败: %w", err)
	}

	s.nodeCacheMu.Lock()
	s.nodeCacheSignature = ""
	s.nodeCache = nil
	s.nodeCacheMu.Unlock()

	s.middleSettingsMu.Lock()
	if data.HasMiddleHistory {
		plain, mErr := json.Marshal(data.MiddleHistory)
		if mErr == nil {
			if sealed, pErr := protectMiddleSettings(plain); pErr == nil {
				blob := append(append([]byte(nil), middleSettingsFileMagic...), sealed...)
				_ = writeBytesAtomic(s.middleSettingsPath(), blob, 0o600)
			}
		}
	} else {
		_ = os.Remove(s.middleSettingsPath())
	}
	s.middleSettingsMu.Unlock()

	bkRoot := filepath.Join(s.dataDir, "bk")
	_ = os.MkdirAll(bkRoot, 0o700)
	for _, bf := range data.Backups {
		cleanRel := filepath.Clean(filepath.FromSlash(strings.TrimSpace(bf.RelPath)))
		if cleanRel == "." || cleanRel == "" || filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
			continue
		}
		target := filepath.Join(bkRoot, cleanRel)
		relCheck, relErr := filepath.Rel(bkRoot, target)
		if relErr != nil || strings.HasPrefix(relCheck, "..") {
			continue
		}
		if err := writeBytesAtomic(target, bf.Content, 0o600); err != nil {
			return fmt.Errorf("还原备份文件 %s 失败: %w", bf.RelPath, err)
		}
		if bf.ModTimeUnix > 0 {
			mt := time.Unix(bf.ModTimeUnix, 0)
			_ = os.Chtimes(target, mt, mt)
		}
	}

	if err := s.importPortableDatabase(data.Database); err != nil {
		return err
	}
	return nil
}

func (s *Service) importPortableDatabase(dbData PortableNodeDatabase) error {
	db, release, err := s.acquireDB()
	if err != nil {
		return fmt.Errorf("初始化节点数据库失败: %w", err)
	}
	defer release()

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开启数据库还原事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	clearTables := []string{
		"DELETE FROM app_settings",
		"DELETE FROM health_status",
		"DELETE FROM node_connection_records",
		"DELETE FROM route_rule_groups",
		"DELETE FROM node_rule_mappings",
		"DELETE FROM node_records",
		"DELETE FROM deleted_records",
	}
	for _, stmt := range clearTables {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("清理旧数据库表失败: %w", err)
		}
	}

	for _, r := range dbData.AppSettings {
		ts := nonEmptyTimestamp(r.UpdatedAt)
		if _, err := tx.Exec(`INSERT OR REPLACE INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)`, r.Key, r.Value, ts); err != nil {
			return err
		}
	}
	for _, r := range dbData.HealthStatus {
		ts := nonEmptyTimestamp(r.LastCheckedAt)
		if _, err := tx.Exec(`INSERT OR REPLACE INTO health_status (vps_alias, vps_ip, node_group, node_tag, filename, inbound_port, fail_count, last_status, last_message, last_checked_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.VPSAlias, r.VPSIP, r.NodeGroup, r.NodeTag, r.Filename, r.InboundPort, r.FailCount, r.LastStatus, r.LastMessage, ts); err != nil {
			return err
		}
	}
	for _, r := range dbData.NodeConnections {
		ts := nonEmptyTimestamp(r.CreatedAt)
		if _, err := tx.Exec(`INSERT INTO node_connection_records (ip, port, username, password, renewal_date, remark, country, connection_str, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.IP, r.Port, r.Username, protectDBSecret(r.Password), nullableString(r.RenewalDate), r.Remark, r.Country, protectDBSecret(r.ConnectionStr), ts); err != nil {
			return err
		}
	}
	for _, r := range dbData.RouteRuleGroups {
		cAt := nonEmptyTimestamp(r.CreatedAt)
		uAt := nonEmptyTimestamp(r.UpdatedAt)
		if _, err := tx.Exec(`INSERT OR REPLACE INTO route_rule_groups (name, description, rules, builtin, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			r.Name, r.Description, r.Rules, r.Builtin, cAt, uAt); err != nil {
			return err
		}
	}
	for _, r := range dbData.NodeRuleMappings {
		ts := nonEmptyTimestamp(r.CreatedAt)
		if _, err := tx.Exec(`INSERT OR REPLACE INTO node_rule_mappings (node_tag, rule_group_name, created_at) VALUES (?, ?, ?)`,
			r.NodeTag, r.RuleGroupName, ts); err != nil {
			return err
		}
	}
	for _, r := range dbData.NodeRecords {
		cAt := nonEmptyTimestamp(r.CreatedAt)
		uAt := nonEmptyTimestamp(r.UpdatedAt)
		if _, err := tx.Exec(`INSERT INTO node_records (country, quantity, created_date, renewal_date, remark, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			r.Country, r.Quantity, nullableString(r.CreatedDate), nullableString(r.RenewalDate), r.Remark, cAt, uAt); err != nil {
			return err
		}
	}
	for _, r := range dbData.DeletedRecords {
		ts := nonEmptyTimestamp(r.DeletedAt)
		if _, err := tx.Exec(`INSERT INTO deleted_records (vps_alias, vps_ip, node_group, node_tag, filename, inbound_port, config_json, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			r.VPSAlias, r.VPSIP, r.NodeGroup, r.NodeTag, r.Filename, r.InboundPort, protectDBSecret(r.ConfigJSON), ts); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交节点数据库还原失败: %w", err)
	}
	_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	return nil
}

func nonEmptyTimestamp(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Now().Format("2006-01-02 15:04:05")
	}
	return v
}

func nullableString(v string) sql.NullString {
	v = strings.TrimSpace(v)
	if v == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: v, Valid: true}
}
