package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type AutoDeleteSettings struct {
	Enabled     bool   `json:"enabled"`
	FailureDays int    `json:"failure_days"`
	CheckTime   string `json:"check_time"`
	Timezone    string `json:"timezone"`
	Concurrency int    `json:"concurrency"`
}

type HealthStatus struct {
	ID            int    `json:"id"`
	VPSAlias      string `json:"vps_alias"`
	VPSIP         string `json:"vps_ip"`
	NodeGroup     string `json:"node_group"`
	NodeTag       string `json:"node_tag"`
	Filename      string `json:"filename"`
	InboundPort   int    `json:"inbound_port"`
	FailCount     int    `json:"fail_count"`
	LastStatus    string `json:"last_status"`
	LastMessage   string `json:"last_message"`
	LastCheckedAt string `json:"last_checked_at"`
}

type AutoDeleteRunResult struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Total   int            `json:"total"`
	Failed  int            `json:"failed"`
	Deleted int            `json:"deleted"`
	Items   []HealthStatus `json:"items"`
}

func defaultAutoDeleteSettings() AutoDeleteSettings {
	return AutoDeleteSettings{Enabled: false, FailureDays: 3, CheckTime: "03:00", Timezone: "Asia/Shanghai", Concurrency: 10}
}

func normalizeAutoDeleteSettings(settings *AutoDeleteSettings) {
	if settings.FailureDays <= 0 {
		settings.FailureDays = 3
	}
	if settings.CheckTime == "" {
		settings.CheckTime = "03:00"
	}
	if settings.Timezone == "" {
		settings.Timezone = "Asia/Shanghai"
	}
	if settings.Concurrency <= 0 || settings.Concurrency > 100 {
		settings.Concurrency = 10
	}
}

func (s *Service) GetAutoDeleteSettings() (AutoDeleteSettings, error) {
	db, release, err := s.acquireDB()
	if err != nil {
		return AutoDeleteSettings{}, err
	}
	defer release()
	settings := defaultAutoDeleteSettings()
	var data string
	err = db.QueryRow(`select value from app_settings where key='auto_delete'`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return AutoDeleteSettings{}, err
	}
	_ = json.Unmarshal([]byte(data), &settings)
	normalizeAutoDeleteSettings(&settings)
	return settings, nil
}

func (s *Service) SaveAutoDeleteSettings(settings AutoDeleteSettings) (AutoDeleteSettings, error) {
	normalizeAutoDeleteSettings(&settings)
	db, release, err := s.acquireDB()
	if err != nil {
		return settings, err
	}
	defer release()
	data, _ := json.Marshal(settings)
	_, err = db.Exec(`insert into app_settings(key,value,updated_at) values('auto_delete',?,?)
		on conflict(key) do update set value=excluded.value,updated_at=excluded.updated_at`, string(data), nowText())
	return settings, err
}

func (s *Service) RunAutoDeleteCheck(vpsAlias string) (AutoDeleteRunResult, error) {
	return s.runAutoDeleteCheck(vpsAlias, false)
}

func (s *Service) runAutoDeleteCheck(vpsAlias string, scheduled bool) (AutoDeleteRunResult, error) {
	if !s.autoDeleteRunMu.TryLock() {
		return AutoDeleteRunResult{Success: false, Message: "自动删除任务正在运行"}, nil
	}
	defer s.autoDeleteRunMu.Unlock()

	settings, err := s.GetAutoDeleteSettings()
	if err != nil {
		return AutoDeleteRunResult{}, err
	}
	if scheduled && !settings.Enabled {
		return AutoDeleteRunResult{Success: true, Message: "自动删除未启用"}, nil
	}

	allNodes, err := s.GetNodes(vpsAlias)
	if err != nil {
		return AutoDeleteRunResult{}, err
	}
	nodes := make([]NodeSummary, 0, len(allNodes))
	skippedDirect := 0
	for _, node := range allNodes {
		outType := strings.ToLower(strings.TrimSpace(node.Outbound))
		if (outType == "" || outType == "direct" || outType == "block" || outType == "dns") &&
			strings.TrimSpace(node.OutboundIP) == "" && node.OutboundPort <= 0 {
			skippedDirect++
			continue
		}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 {
		msg := "检测完成：当前无配置落地代理的节点需要检查（直连节点已自动跳过）"
		if skippedDirect == 0 {
			msg = "检测完成：当前没有可检测的节点"
		}
		return AutoDeleteRunResult{Success: true, Message: msg, Total: 0, Failed: 0, Deleted: 0, Items: []HealthStatus{}}, nil
	}
	db, release, err := s.acquireDB()
	if err != nil {
		return AutoDeleteRunResult{}, err
	}
	defer release()
	now := nowText()
	failedItems := []HealthStatus{}
	deleteByAlias := map[string][]string{}
	deleted := 0
	checks := make([]CheckResult, len(nodes))
	jobs := make(chan int)
	workerCount := settings.Concurrency
	if workerCount <= 0 {
		workerCount = 10
	}
	if workerCount > len(nodes) {
		workerCount = len(nodes)
	}
	var checkWG sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		checkWG.Add(1)
		go func() {
			defer checkWG.Done()
			for index := range jobs {
				node := nodes[index]
				checks[index] = s.checkNodeOutboundHealth(node)
			}
		}()
	}
	for index := range nodes {
		jobs <- index
	}
	close(jobs)
	checkWG.Wait()
	tx, txErr := db.Begin()
	if txErr != nil {
		return AutoDeleteRunResult{}, txErr
	}
	upsertStmt, prepErr := tx.Prepare(`insert into health_status(vps_alias,vps_ip,node_group,node_tag,filename,inbound_port,fail_count,last_status,last_message,last_checked_at)
			values(?,?,?,?,?,?,?,?,?,?)
			on conflict(vps_alias,filename) do update set vps_ip=excluded.vps_ip,node_group=excluded.node_group,node_tag=excluded.node_tag,
			inbound_port=excluded.inbound_port,fail_count=excluded.fail_count,last_status=excluded.last_status,last_message=excluded.last_message,last_checked_at=excluded.last_checked_at`)
	if prepErr != nil {
		_ = tx.Rollback()
		return AutoDeleteRunResult{}, prepErr
	}
	for index, node := range nodes {
		status := "ok"
		message := "正常"
		failCount := 0
		result := checks[index]
		if node.OutboundIP == "" || node.OutboundPort <= 0 || !result.Success {
			status = "failed"
			message = firstNonEmpty(result.Message, "落地地址不可用")
			failCount = 1
		}
		vps, _ := s.getVPS(node.VPSAlias)
		if status == "failed" {
			var oldCount int
			_ = tx.QueryRow(`select coalesce(fail_count,0) from health_status where vps_alias=? and filename=?`, node.VPSAlias, node.FileName).Scan(&oldCount)
			failCount += oldCount
		}
		_, _ = upsertStmt.Exec(
			node.VPSAlias, vps.Address, groupFromTag(node.Tag), node.Tag, node.FileName, node.ListenPort, failCount, status, message, now)
		if status == "failed" {
			item := HealthStatus{VPSAlias: node.VPSAlias, VPSIP: vps.Address, NodeGroup: groupFromTag(node.Tag), NodeTag: node.Tag, Filename: node.FileName, InboundPort: node.ListenPort, FailCount: failCount, LastStatus: status, LastMessage: message, LastCheckedAt: now}
			failedItems = append(failedItems, item)
			if !scheduled || failCount >= settings.FailureDays {
				deleteByAlias[node.VPSAlias] = append(deleteByAlias[node.VPSAlias], node.FileName)
			}
		}
	}
	_ = upsertStmt.Close()
	if err := tx.Commit(); err != nil {
		return AutoDeleteRunResult{}, err
	}
	for alias, filenames := range deleteByAlias {
		count, err := s.moveNodesToDeletedRecords(alias, filenames)
		if err != nil {
			return AutoDeleteRunResult{}, err
		}
		deleted += count
		delTx, delErr := db.Begin()
		if delErr == nil {
			for _, filename := range filenames {
				_, _ = delTx.Exec(`delete from health_status where vps_alias=? and filename=?`, alias, filename)
			}
			_ = delTx.Commit()
		}
	}
	skipNote := ""
	if skippedDirect > 0 {
		skipNote = fmt.Sprintf("（已跳过直连节点 %d 个）", skippedDirect)
	}
	message := fmt.Sprintf("检测完成：检查 %d 个%s，失败 %d 个，转入删除记录 %d 个。本次只修改本地配置，未改动远端服务器", len(nodes), skipNote, len(failedItems), deleted)
	if scheduled {
		message = fmt.Sprintf("定时检测完成：检查 %d 个%s，失败 %d 个，转入删除记录 %d 个。本次只修改本地配置，未改动远端服务器", len(nodes), skipNote, len(failedItems), deleted)
	}
	return AutoDeleteRunResult{Success: true, Message: message, Total: len(nodes), Failed: len(failedItems), Deleted: deleted, Items: failedItems}, nil
}

func (s *Service) checkNodeOutboundHealth(node NodeSummary) CheckResult {
	host := strings.TrimSpace(node.OutboundIP)
	if host == "" || node.OutboundPort <= 0 {
		return CheckResult{Success: false, Message: "落地地址或端口为空"}
	}
	if !strings.EqualFold(strings.TrimSpace(node.Outbound), "socks") {
		return s.TestTCP(host, node.OutboundPort)
	}
	start := time.Now()
	addr := net.JoinHostPort(host, strconv.Itoa(node.OutboundPort))
	conn, err := net.DialTimeout("tcp", addr, 6*time.Second)
	if err != nil {
		return CheckResult{Success: false, Message: fmt.Sprintf("TCP 连接失败: %v", err)}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(6 * time.Second))

	hasAuth := node.OutboundUsername != "" || node.OutboundPassword != ""
	var greeting []byte
	if hasAuth {
		greeting = []byte{0x05, 0x02, 0x00, 0x02}
	} else {
		greeting = []byte{0x05, 0x01, 0x00}
	}
	if _, err := conn.Write(greeting); err != nil {
		return CheckResult{Success: false, Message: fmt.Sprintf("SOCKS5 握手发送失败: %v", err)}
	}
	methodResp := make([]byte, 2)
	if _, err := io.ReadFull(conn, methodResp); err != nil {
		return CheckResult{Success: false, Message: fmt.Sprintf("SOCKS5 握手无响应: %v", err)}
	}
	if methodResp[0] != 0x05 || methodResp[1] == 0xFF {
		return CheckResult{Success: false, Message: "SOCKS5 握手被拒绝"}
	}
	if methodResp[1] == 0x02 {
		uBytes := []byte(node.OutboundUsername)
		pBytes := []byte(node.OutboundPassword)
		if len(uBytes) > 255 || len(pBytes) > 255 {
			return CheckResult{Success: false, Message: "SOCKS5 账号或密码长度超限"}
		}
		authReq := make([]byte, 0, 3+len(uBytes)+len(pBytes))
		authReq = append(authReq, 0x01, byte(len(uBytes)))
		authReq = append(authReq, uBytes...)
		authReq = append(authReq, byte(len(pBytes)))
		authReq = append(authReq, pBytes...)
		if _, err := conn.Write(authReq); err != nil {
			return CheckResult{Success: false, Message: fmt.Sprintf("SOCKS5 认证发送失败: %v", err)}
		}
		authResp := make([]byte, 2)
		if _, err := io.ReadFull(conn, authResp); err != nil {
			return CheckResult{Success: false, Message: fmt.Sprintf("SOCKS5 认证无响应: %v", err)}
		}
		if authResp[1] != 0x00 {
			return CheckResult{Success: false, Message: "SOCKS5 账号密码认证失败"}
		}
	}
	return CheckResult{Success: true, Message: "SOCKS5 正常", Latency: time.Since(start).Milliseconds()}
}

func (s *Service) moveNodesToDeletedRecords(alias string, filenames []string) (int, error) {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, filename := range filenames {
		config, ok := configs[filename]
		if !ok {
			continue
		}
		if err := s.createDeletedRecord(alias, filename, config); err != nil {
			return deleted, err
		}
		delete(configs, filename)
		deleted++
	}
	if deleted == 0 {
		return 0, nil
	}
	return deleted, s.saveNodeConfigMap(alias, configs)
}

func (s *Service) StartAutoDeleteScheduler(ctx context.Context) {
	s.autoDeleteSchedulerOnce.Do(func() {
		go s.autoDeleteScheduler(ctx)
	})
}

func (s *Service) autoDeleteScheduler(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	check := func() {
		settings, err := s.GetAutoDeleteSettings()
		if err != nil || !settings.Enabled {
			return
		}
		loc, err := time.LoadLocation(settings.Timezone)
		if err != nil {
			loc = time.Local
		}
		now := time.Now().In(loc)
		checkTime, err := time.Parse("15:04", settings.CheckTime)
		if err != nil {
			return
		}
		if now.Hour() != checkTime.Hour() || now.Minute() != checkTime.Minute() {
			return
		}
		dateKey := now.Format("2006-01-02")
		s.autoDeleteSchedulerMu.Lock()
		if s.lastAutoDeleteDate == dateKey {
			s.autoDeleteSchedulerMu.Unlock()
			return
		}
		s.lastAutoDeleteDate = dateKey
		s.autoDeleteSchedulerMu.Unlock()
		_, _ = s.runAutoDeleteCheck("", true)
	}
	select {
	case <-ctx.Done():
		return
	default:
	}
	check()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func (s *Service) GetHealthStatus() ([]HealthStatus, error) {
	db, release, err := s.acquireDB()
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := db.Query(`select id,coalesce(vps_alias,''),coalesce(vps_ip,''),coalesce(node_group,''),coalesce(node_tag,''),coalesce(filename,''),coalesce(inbound_port,0),coalesce(fail_count,0),coalesce(last_status,''),coalesce(last_message,''),coalesce(last_checked_at,'') from health_status order by last_checked_at desc,id desc limit 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []HealthStatus{}
	for rows.Next() {
		var item HealthStatus
		if err := rows.Scan(&item.ID, &item.VPSAlias, &item.VPSIP, &item.NodeGroup, &item.NodeTag, &item.Filename, &item.InboundPort, &item.FailCount, &item.LastStatus, &item.LastMessage, &item.LastCheckedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Service) ClearHealthStatus(confirmText string) (int, error) {
	if strings.TrimSpace(confirmText) != "确认清空" {
		return 0, errors.New("请输入：确认清空")
	}
	db, release, err := s.acquireDB()
	if err != nil {
		return 0, err
	}
	defer release()
	result, err := db.Exec(`delete from health_status`)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}
