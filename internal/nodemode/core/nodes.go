package core

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"
)

type AddNodeRequest struct {
	VPSAlias         string          `json:"vpsAlias"`
	GroupName        string          `json:"groupName"`
	InboundProtocol  string          `json:"inboundProtocol"`
	OutboundProtocol string          `json:"outboundProtocol"`
	StartPort        int             `json:"startPort"`
	Count            int             `json:"count"`
	TLSEnabled       bool            `json:"tlsEnabled"`
	RealityEnabled   bool            `json:"realityEnabled"`
	RealitySNI       string          `json:"realitySni"`
	OutboundLines    string          `json:"outboundLines"`
	OutboundDetails  map[string]any  `json:"outboundDetails"`
	RawConfigs       json.RawMessage `json:"rawConfigs"`
}

type AddNodeGroupRequest struct {
	GroupName     string `json:"groupName"`
	OutboundLines string `json:"outboundLines"`
	Count         int    `json:"count"`
}

type BatchAddNodeRequest struct {
	VPSAlias         string                `json:"vpsAlias"`
	InboundProtocol  string                `json:"inboundProtocol"`
	OutboundProtocol string                `json:"outboundProtocol"`
	StartPort        int                   `json:"startPort"`
	TLSEnabled       bool                  `json:"tlsEnabled"`
	RealityEnabled   bool                  `json:"realityEnabled"`
	RealitySNI       string                `json:"realitySni"`
	Groups           []AddNodeGroupRequest `json:"groups"`
}

type MultiIPNodeRequest struct {
	VPSAlias        string   `json:"vpsAlias"`
	GroupName       string   `json:"groupName"`
	InboundProtocol string   `json:"inboundProtocol"`
	StartPort       int      `json:"startPort"`
	IncludeIPv6     bool     `json:"includeIpv6,omitempty"`
	RealitySNI      string   `json:"realitySni"`
	IPs             []string `json:"ips"`
}

type VPSIPList struct {
	Alias            string   `json:"alias"`
	IPs              []string `json:"ips"`
	PrivateIPs       []string `json:"private_ips,omitempty"`
	Count            int      `json:"count"`
	TotalCount       int      `json:"total_count"`
	CreatedIPCount   int      `json:"created_ip_count"`
	DefaultStartPort int      `json:"default_start_port"`
}

type ModifyOutboundChange struct {
	FileName    string `json:"fileName"`
	Tag         string `json:"tag"`
	Port        int    `json:"port"`
	OldOutbound string `json:"oldOutbound"`
	NewOutbound string `json:"newOutbound"`
}

type ModifyOutboundPreview struct {
	Success   bool                   `json:"success"`
	Message   string                 `json:"message"`
	Changes   []ModifyOutboundChange `json:"changes"`
	Unmatched []string               `json:"unmatched,omitempty"`
}

type NodeDefaults struct {
	DefaultStartPort int   `json:"default_start_port"`
	UsedPorts        []int `json:"used_ports"`
	UsedPortCount    int   `json:"used_port_count"`
}

type OperationResult struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Count   int      `json:"count"`
	Items   []string `json:"items"`
}

// allocateSequentialPorts 优先按当前最大端口顺延分配；仅当尾部顺序空间不足（超过 65535）时，
// 才回绕从 defaultStart（默认 20000）起顺查空闲端口（优先连续段，碎片化时按升序复用空闲端口）。
func allocateSequentialPorts(configs map[string]map[string]any, requestedStart int, count int, defaultStart int) ([]int, error) {
	if count <= 0 {
		return nil, errors.New("节点数量必须大于 0")
	}
	if defaultStart <= 0 {
		defaultStart = 20000
	}
	if requestedStart > 0 {
		if requestedStart > 65535 || requestedStart+count-1 > 65535 {
			return nil, errors.New("端口范围超出限制")
		}
		if conflicts := usedPortsInRange(configs, requestedStart, count); len(conflicts) > 0 {
			return nil, fmt.Errorf("端口已被占用: %v", conflicts)
		}
		ports := make([]int, count)
		for i := 0; i < count; i++ {
			ports[i] = requestedStart + i
		}
		return ports, nil
	}

	used := map[int]bool{}
	maxPort := 0
	for _, cfg := range configs {
		if p := extractListenPort(cfg); p > 0 {
			used[p] = true
			if p > maxPort {
				maxPort = p
			}
		}
	}

	// 1. 优先从最大已用端口之后顺延分配
	if candidate := nextStartPort(maxPort, defaultStart); candidate > 0 && candidate+count-1 <= 65535 {
		ports := make([]int, count)
		for i := 0; i < count; i++ {
			ports[i] = candidate + i
		}
		return ports, nil
	}

	// 2. 尾部已满，回绕到最初（defaultStart）优先找连续空闲段
	for port := defaultStart; port <= 65535-count+1; port++ {
		ok := true
		for i := 0; i < count; i++ {
			if used[port+i] {
				ok = false
				break
			}
		}
		if ok {
			ports := make([]int, count)
			for i := 0; i < count; i++ {
				ports[i] = port + i
			}
			return ports, nil
		}
	}

	// 3. 若无连续空闲段，则从 defaultStart 起按升序回收零散空闲端口
	ports := make([]int, 0, count)
	for port := defaultStart; port <= 65535 && len(ports) < count; port++ {
		if !used[port] {
			ports = append(ports, port)
		}
	}
	if len(ports) < count {
		return nil, errors.New("端口范围超出限制，无足够空闲端口")
	}
	return ports, nil
}

func deduplicateOutbounds(outbounds []map[string]any) []map[string]any {
	if len(outbounds) <= 1 {
		return outbounds
	}
	seen := make(map[string]bool, len(outbounds))
	unique := make([]map[string]any, 0, len(outbounds))
	for _, ob := range outbounds {
		key, _ := json.Marshal(ob)
		ks := string(key)
		if seen[ks] {
			continue
		}
		seen[ks] = true
		unique = append(unique, ob)
	}
	return unique
}

func (s *Service) AddNodes(req AddNodeRequest) (OperationResult, error) {
	req.VPSAlias = strings.TrimSpace(req.VPSAlias)
	req.GroupName = strings.TrimSpace(req.GroupName)
	if req.VPSAlias == "" {
		return OperationResult{Success: false, Message: "VPS 不能为空"}, nil
	}
	if req.Count <= 0 {
		req.Count = 1
	}
	if req.InboundProtocol == "" {
		req.InboundProtocol = "vless"
	}
	if req.OutboundProtocol == "" {
		req.OutboundProtocol = "socks"
	}
	vps, err := s.getVPS(req.VPSAlias)
	if err != nil {
		return OperationResult{Success: false, Message: err.Error()}, nil
	}
	unlock := s.lockNodeConfigAliases(req.VPSAlias)
	defer unlock()
	fallbackName := defaultNodeNameBase(req.VPSAlias, vps)
	configs, err := s.loadNodeConfigMap(req.VPSAlias)
	if err != nil {
		return OperationResult{}, err
	}
	assignedPorts, err := allocateSequentialPorts(configs, req.StartPort, req.Count, 20000)
	if err != nil {
		return OperationResult{Success: false, Message: err.Error()}, nil
	}
	outbounds := deduplicateOutbounds(parseOutboundLines(req.OutboundLines, req.OutboundProtocol))
	if len(outbounds) == 0 && req.OutboundDetails != nil {
		outbounds = append(outbounds, req.OutboundDetails)
	}
	if len(outbounds) == 0 {
		outbounds = append(outbounds, defaultOutbound(req.OutboundProtocol))
	}

	created := []string{}
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	for i := 0; i < req.Count; i++ {
		outbound := cloneMap(outbounds[i%len(outbounds)])
		password := randomUUID()
		port := assignedPorts[i]
		groupName := resolvedNodeGroupName(req.GroupName, outbound, fallbackName)
		config := generateConfig(groupName, req.InboundProtocol, port, password, req.OutboundProtocol, outbound, req.TLSEnabled, req.RealityEnabled, req.RealitySNI)
		tag := extractNodeTag(config)
		fileName := strings.ToLower(safeFileName(tag)) + ".json"
		if _, exists := configs[fileName]; exists {
			return OperationResult{Success: false, Message: fmt.Sprintf("节点名称已存在: %s", tag)}, nil
		}
		setNodeMetadata(config, createdAt)
		explicitGroup := strings.TrimSpace(req.GroupName)
		if explicitGroup == "" {
			explicitGroup = extractGroupFromTag(tag, createdAt)
		}
		setNodeGroupMetadata(config, explicitGroup)
		configs[fileName] = config
		created = append(created, fileName)
	}
	if err := s.saveNodeConfigMap(req.VPSAlias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: "节点已添加", Count: len(created), Items: created}, nil
}

func (s *Service) BatchAddNodes(req BatchAddNodeRequest) (OperationResult, error) {
	req.VPSAlias = strings.TrimSpace(req.VPSAlias)
	if req.VPSAlias == "" {
		return OperationResult{Success: false, Message: "VPS 不能为空"}, nil
	}
	if req.InboundProtocol == "" {
		req.InboundProtocol = "vless"
	}
	if req.OutboundProtocol == "" {
		req.OutboundProtocol = "socks"
	}
	vps, err := s.getVPS(req.VPSAlias)
	if err != nil {
		return OperationResult{Success: false, Message: err.Error()}, nil
	}
	unlock := s.lockNodeConfigAliases(req.VPSAlias)
	defer unlock()
	fallbackName := defaultNodeNameBase(req.VPSAlias, vps)
	configs, err := s.loadNodeConfigMap(req.VPSAlias)
	if err != nil {
		return OperationResult{}, err
	}
	totalCount := 0
	for i := range req.Groups {
		req.Groups[i].GroupName = strings.TrimSpace(req.Groups[i].GroupName)
		if req.Groups[i].Count <= 0 {
			req.Groups[i].Count = 1
		}
		totalCount += req.Groups[i].Count
	}
	if totalCount <= 0 {
		return OperationResult{Success: false, Message: "没有需要添加的节点"}, nil
	}
	assignedPorts, err := allocateSequentialPorts(configs, req.StartPort, totalCount, 20000)
	if err != nil {
		return OperationResult{Success: false, Message: err.Error()}, nil
	}
	created := []string{}
	portIndex := 0
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	pending := map[string]bool{}
	for _, group := range req.Groups {
		outbounds := deduplicateOutbounds(parseOutboundLines(group.OutboundLines, req.OutboundProtocol))
		if len(outbounds) == 0 {
			outbounds = append(outbounds, defaultOutbound(req.OutboundProtocol))
		}
		for i := 0; i < group.Count; i++ {
			outbound := cloneMap(outbounds[i%len(outbounds)])
			groupName := resolvedNodeGroupName(group.GroupName, outbound, fallbackName)
			config := generateConfig(groupName, req.InboundProtocol, assignedPorts[portIndex], randomUUID(), req.OutboundProtocol, outbound, req.TLSEnabled, req.RealityEnabled, req.RealitySNI)
			tag := extractNodeTag(config)
			fileName := strings.ToLower(safeFileName(tag)) + ".json"
			if _, exists := configs[fileName]; exists || pending[fileName] {
				return OperationResult{Success: false, Message: fmt.Sprintf("节点名称已存在: %s", tag)}, nil
			}
			pending[fileName] = true
			setNodeMetadata(config, createdAt)
			explicitGroup := strings.TrimSpace(group.GroupName)
			if explicitGroup == "" {
				explicitGroup = extractGroupFromTag(tag, createdAt)
			}
			setNodeGroupMetadata(config, explicitGroup)
			configs[fileName] = config
			created = append(created, fileName)
			portIndex++
		}
	}
	if err := s.saveNodeConfigMap(req.VPSAlias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: "节点已添加", Count: len(created), Items: created}, nil
}

func (s *Service) DetectVPSIPs(alias string) (VPSIPList, error) {
	ips, err := s.detectVPSIPsWithOptions(alias, true)
	if err != nil {
		return VPSIPList{}, err
	}
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return VPSIPList{}, err
	}
	available := uncreatedMultiIPs(ips, configs)
	privateIPs := []string{}
	for _, ipStr := range available {
		if parsed := net.ParseIP(ipStr); parsed != nil && parsed.IsPrivate() {
			privateIPs = append(privateIPs, ipStr)
		}
	}
	createdCount := len(cleanMultiIPList(ips)) - len(available)
	if createdCount < 0 {
		createdCount = 0
	}
	start := firstFreePort(configs, len(available), 20000)
	if start <= 0 {
		start = nextStartPort(maxListenPort(configs), 20000)
	}
	return VPSIPList{Alias: alias, IPs: available, PrivateIPs: privateIPs, Count: len(available), TotalCount: len(cleanMultiIPList(ips)), CreatedIPCount: createdCount, DefaultStartPort: start}, nil
}

func (s *Service) AddMultiIPNodes(req MultiIPNodeRequest) (OperationResult, error) {
	req.VPSAlias = strings.TrimSpace(req.VPSAlias)
	req.GroupName = strings.TrimSpace(req.GroupName)
	if req.VPSAlias == "" {
		return OperationResult{Success: false, Message: "VPS 不能为空"}, nil
	}
	req.InboundProtocol = strings.TrimSpace(req.InboundProtocol)
	if req.InboundProtocol == "" {
		req.InboundProtocol = "vless"
	}
	realityEnabled := req.InboundProtocol == "vless-reality"
	inboundProtocol := req.InboundProtocol
	if realityEnabled {
		inboundProtocol = "vless"
	}
	ips := cleanMultiIPList(req.IPs)
	if len(ips) == 0 {
		detectedIPs, err := s.detectVPSIPsWithOptions(req.VPSAlias, req.IncludeIPv6)
		if err != nil {
			return OperationResult{}, err
		}
		ips = cleanMultiIPList(detectedIPs)
	}
	if len(ips) == 0 {
		return OperationResult{Success: false, Message: "未检测到可用公网 IP"}, nil
	}
	unlock := s.lockNodeConfigAliases(req.VPSAlias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(req.VPSAlias)
	if err != nil {
		return OperationResult{}, err
	}
	ips = uncreatedMultiIPs(ips, configs)
	if len(ips) == 0 {
		return OperationResult{Success: false, Message: "没有检测到未创建协议的 IP"}, nil
	}
	explicitStartPort := req.StartPort > 0
	if req.StartPort <= 0 {
		req.StartPort = firstFreePort(configs, len(ips), 20000)
	}
	if conflicts := usedPortsInRange(configs, req.StartPort, len(ips)); len(conflicts) > 0 {
		if explicitStartPort {
			suggested := firstFreePort(configs, len(ips), 20000)
			return OperationResult{Success: false, Message: fmt.Sprintf("起始端口 %d 存在冲突端口 %v，建议改用起始端口 %d", req.StartPort, conflicts, suggested)}, nil
		}
		req.StartPort = firstFreePort(configs, len(ips), 20000)
	}
	if req.StartPort <= 0 || req.StartPort > 65535 || req.StartPort+len(ips)-1 > 65535 {
		return OperationResult{Success: false, Message: "端口范围超出限制"}, nil
	}
	if conflicts := usedPortsInRange(configs, req.StartPort, len(ips)); len(conflicts) > 0 {
		return OperationResult{Success: false, Message: fmt.Sprintf("端口已被占用: %v", conflicts)}, nil
	}
	pending := make(map[string]bool, len(ips))
	for _, ip := range ips {
		tag := multiIPNodeTag(req.GroupName, ip, req.InboundProtocol)
		fileName := strings.ToLower(safeFileName(tag)) + ".json"
		if _, exists := configs[fileName]; exists || pending[fileName] {
			return OperationResult{Success: false, Message: fmt.Sprintf("节点名称已存在: %s", tag)}, nil
		}
		pending[fileName] = true
	}
	created := make([]string, 0, len(ips))
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	for i, ip := range ips {
		port := req.StartPort + i
		tag := multiIPNodeTag(req.GroupName, ip, req.InboundProtocol)
		config := generateConfigWithTag(tag, inboundProtocol, ip, port, randomUUID(), "direct", directOutboundForIP(ip), true, realityEnabled, req.RealitySNI)
		fileName := strings.ToLower(safeFileName(tag)) + ".json"
		setNodeMetadata(config, createdAt)
		setNodeGroupMetadata(config, req.GroupName)
		configs[fileName] = config
		created = append(created, fileName)
	}
	if err := s.saveNodeConfigMap(req.VPSAlias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: fmt.Sprintf("多IP节点已添加：%d 个", len(created)), Count: len(created), Items: created}, nil
}

func (s *Service) DeleteNode(alias string, filename string) (OperationResult, error) {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return OperationResult{}, err
	}
	if _, ok := configs[filename]; !ok {
		return OperationResult{Success: false, Message: "节点不存在"}, nil
	}
	if err := s.createDeletedRecord(alias, filename, configs[filename]); err != nil {
		return OperationResult{Success: false, Message: "保存删除记录失败"}, fmt.Errorf("保存删除记录失败: %w", err)
	}
	delete(configs, filename)
	if err := s.saveNodeConfigMap(alias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: "节点已删除", Count: 1, Items: []string{filename}}, nil
}

func (s *Service) GetNodeDefaults(alias string, count int) (NodeDefaults, error) {
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return NodeDefaults{}, err
	}
	if count <= 0 {
		count = 1
	}
	ports := usedPortsFromConfigs(configs)
	start := firstFreePort(configs, count, 20000)
	if start <= 0 {
		start = 20000
	}
	return NodeDefaults{DefaultStartPort: start, UsedPorts: ports, UsedPortCount: len(ports)}, nil
}

func (s *Service) BatchDeleteNodes(alias string, filenames []string) (OperationResult, error) {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return OperationResult{}, err
	}
	deleted := []string{}
	deletedConfigs := map[string]map[string]any{}
	for _, filename := range filenames {
		if config, ok := configs[filename]; ok {
			deletedConfigs[filename] = config
			delete(configs, filename)
			deleted = append(deleted, filename)
		}
	}
	if err := s.createDeletedRecords(alias, deletedConfigs); err != nil {
		return OperationResult{}, err
	}
	if err := s.saveNodeConfigMap(alias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: "批量删除完成", Count: len(deleted), Items: deleted}, nil
}

func (s *Service) ForceDeleteNodes(alias string, filenames []string) (OperationResult, error) {
	return s.BatchDeleteNodes(alias, filenames)
}

func (s *Service) DeleteNodeGroup(alias string, group string) (OperationResult, error) {
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return OperationResult{}, err
	}
	targetGroup := resolveTargetGroupName(configs, group)
	deleted := []string{}
	deletedConfigs := map[string]map[string]any{}
	for filename, config := range configs {
		if nodeMatchesGroup(config, targetGroup) {
			deletedConfigs[filename] = config
			delete(configs, filename)
			deleted = append(deleted, filename)
		}
	}
	if len(deleted) == 0 {
		return OperationResult{Success: false, Message: fmt.Sprintf("未找到节点组 %s 的节点", group)}, nil
	}
	if err := s.createDeletedRecords(alias, deletedConfigs); err != nil {
		return OperationResult{}, err
	}
	if err := s.saveNodeConfigMap(alias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: fmt.Sprintf("节点组 %s 已删除，共 %d 个节点", targetGroup, len(deleted)), Count: len(deleted), Items: deleted}, nil
}

type outboundMappingEntry struct {
	MatchIP  string
	Outbound map[string]any
}

func parseOutboundMappingLines(text string, protocol string) []outboundMappingEntry {
	entries := []outboundMappingEntry{}
	for _, rawLine := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		matchIP := ""
		outboundText := line
		if idx := strings.Index(line, "=>"); idx > 0 {
			matchIP = normalizeServerAddress(strings.TrimSpace(line[:idx]))
			outboundText = strings.TrimSpace(line[idx+2:])
		}
		parsed := parseOutboundLines(outboundText, protocol)
		for _, ob := range parsed {
			targetMatch := matchIP
			if targetMatch == "" {
				targetMatch = normalizeServerAddress(asString(ob["server"]))
			}
			entries = append(entries, outboundMappingEntry{MatchIP: targetMatch, Outbound: ob})
		}
	}
	return entries
}

func formatOutboundBrief(outbound map[string]any) string {
	if outbound == nil {
		return "-"
	}
	server := asString(outbound["server"])
	port := asInt(outbound["server_port"])
	user := asString(outbound["username"])
	if server == "" {
		return asString(outbound["type"])
	}
	if user != "" {
		return fmt.Sprintf("%s:%d (%s)", server, port, user)
	}
	return fmt.Sprintf("%s:%d", server, port)
}

func (s *Service) PreviewModifyNodeOutbounds(alias string, filenames []string, outboundLines string, outboundProtocol string) (ModifyOutboundPreview, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return ModifyOutboundPreview{Success: false, Message: "VPS 不能为空"}, nil
	}
	entries := parseOutboundMappingLines(outboundLines, outboundProtocol)
	if len(entries) == 0 {
		return ModifyOutboundPreview{Success: false, Message: "落地代理为空或格式错误"}, nil
	}
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return ModifyOutboundPreview{}, err
	}
	if len(configs) == 0 {
		return ModifyOutboundPreview{Success: false, Message: "该 VPS 暂无可修改的节点"}, nil
	}
	target := map[string]bool{}
	for _, fn := range filenames {
		fn = strings.TrimSpace(fn)
		if fn != "" {
			target[fn] = true
		}
	}
	changes := []ModifyOutboundChange{}
	unmatched := []string{}
	sortedFilenames := make([]string, 0, len(configs))
	for fn := range configs {
		if len(target) > 0 && !target[fn] {
			continue
		}
		sortedFilenames = append(sortedFilenames, fn)
	}
	sort.Slice(sortedFilenames, func(i, j int) bool {
		pi, pj := extractListenPort(configs[sortedFilenames[i]]), extractListenPort(configs[sortedFilenames[j]])
		if pi != pj {
			return pi < pj
		}
		return sortedFilenames[i] < sortedFilenames[j]
	})
	if len(target) > 0 {
		for i, fn := range sortedFilenames {
			cfg := configs[fn]
			idx := findEditableOutboundIndex(cfg)
			var oldOb map[string]any
			if outs, ok := cfg["outbounds"].([]any); ok && idx >= 0 && idx < len(outs) {
				oldOb, _ = outs[idx].(map[string]any)
			}
			newOb := entries[i%len(entries)].Outbound
			changes = append(changes, ModifyOutboundChange{
				FileName: fn, Tag: extractNodeTag(cfg), Port: extractListenPort(cfg),
				OldOutbound: formatOutboundBrief(oldOb), NewOutbound: formatOutboundBrief(newOb),
			})
		}
	} else {
		for _, entry := range entries {
			if entry.MatchIP == "" {
				continue
			}
			matched := 0
			for _, fn := range sortedFilenames {
				cfg := configs[fn]
				idx := findMatchingOutboundIndex(cfg, entry.MatchIP)
				if idx < 0 {
					continue
				}
				var oldOb map[string]any
				if outs, ok := cfg["outbounds"].([]any); ok && idx < len(outs) {
					oldOb, _ = outs[idx].(map[string]any)
				}
				changes = append(changes, ModifyOutboundChange{
					FileName: fn, Tag: extractNodeTag(cfg), Port: extractListenPort(cfg),
					OldOutbound: formatOutboundBrief(oldOb), NewOutbound: formatOutboundBrief(entry.Outbound),
				})
				matched++
			}
			if matched == 0 {
				unmatched = append(unmatched, entry.MatchIP)
			}
		}
	}
	if len(changes) == 0 {
		return ModifyOutboundPreview{Success: false, Message: "未匹配到可修改的节点", Unmatched: unmatched}, nil
	}
	msg := fmt.Sprintf("预览完成：预计修改 %d 个节点", len(changes))
	if len(unmatched) > 0 {
		msg += fmt.Sprintf("，未匹配 %d 个目标 IP（%s）", len(unmatched), strings.Join(unmatched, ", "))
	}
	return ModifyOutboundPreview{Success: true, Message: msg, Changes: changes, Unmatched: unmatched}, nil
}

func (s *Service) ModifyNodeOutbounds(alias string, filenames []string, outboundLines string, outboundProtocol string) (OperationResult, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return OperationResult{Success: false, Message: "VPS 不能为空"}, nil
	}
	entries := parseOutboundMappingLines(outboundLines, outboundProtocol)
	if len(entries) == 0 {
		return OperationResult{Success: false, Message: "落地代理为空或格式错误"}, nil
	}
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return OperationResult{}, err
	}
	if len(configs) == 0 {
		return OperationResult{Success: false, Message: "该 VPS 暂无可修改的节点"}, nil
	}
	_, _ = s.BackupNow(alias)

	target := map[string]bool{}
	for _, filename := range filenames {
		filename = strings.TrimSpace(filename)
		if filename != "" {
			target[filename] = true
		}
	}

	changed := []string{}

	if len(target) > 0 {
		targetFilenames := []string{}
		for filename := range target {
			if _, exists := configs[filename]; exists {
				targetFilenames = append(targetFilenames, filename)
			}
		}
		if len(targetFilenames) == 0 {
			return OperationResult{Success: false, Message: "未找到选中的节点配置"}, nil
		}
		sort.Slice(targetFilenames, func(i, j int) bool {
			portI := extractListenPort(configs[targetFilenames[i]])
			portJ := extractListenPort(configs[targetFilenames[j]])
			if portI != portJ {
				return portI < portJ
			}
			return targetFilenames[i] < targetFilenames[j]
		})
		for i, filename := range targetFilenames {
			config := configs[filename]
			outbound := cloneMap(entries[i%len(entries)].Outbound)
			index := findEditableOutboundIndex(config)
			if index >= 0 {
				applyOutboundAt(config, index, outbound)
			} else {
				applyOutbound(config, outbound)
			}
			configs[filename] = config
			changed = append(changed, filename)
		}
		if err := s.saveNodeConfigMap(alias, configs); err != nil {
			return OperationResult{}, err
		}
		var message string
		if len(entries) == len(changed) {
			message = fmt.Sprintf("提交 %d 条落地已成功更新至 %d 个选中节点", len(entries), len(changed))
		} else {
			message = fmt.Sprintf("提交 %d 条落地已循环应用至 %d 个选中节点", len(entries), len(changed))
		}
		return OperationResult{Success: true, Message: message, Count: len(changed), Items: changed}, nil
	}

	// len(target) == 0: 支持同 IP 精确匹配或 "旧IP => 新落地" 映射替换
	failed := []string{}
	changedSet := map[string]bool{}
	matchedOutboundCount := 0

	sortedFilenames := make([]string, 0, len(configs))
	for filename := range configs {
		sortedFilenames = append(sortedFilenames, filename)
	}
	sort.Slice(sortedFilenames, func(i, j int) bool {
		portI := extractListenPort(configs[sortedFilenames[i]])
		portJ := extractListenPort(configs[sortedFilenames[j]])
		if portI != portJ {
			return portI < portJ
		}
		return sortedFilenames[i] < sortedFilenames[j]
	})

	for _, entry := range entries {
		targetServer := entry.MatchIP
		if targetServer == "" {
			continue
		}
		matchedThisOutbound := 0
		for _, filename := range sortedFilenames {
			config := configs[filename]
			idx := findMatchingOutboundIndex(config, targetServer)
			if idx < 0 {
				continue
			}
			applyOutboundAt(config, idx, cloneMap(entry.Outbound))
			configs[filename] = config
			if !changedSet[filename] {
				changedSet[filename] = true
				changed = append(changed, filename)
			}
			matchedThisOutbound++
		}
		if matchedThisOutbound == 0 {
			failed = append(failed, targetServer)
		} else {
			matchedOutboundCount++
		}
	}

	if len(changed) == 0 {
		if len(failed) > 0 {
			return OperationResult{Success: false, Message: fmt.Sprintf("未匹配到 IP 为 %s 的落地节点，未进行任何修改", strings.Join(failed, ", "))}, nil
		}
		return OperationResult{Success: false, Message: "未匹配到任何相同 IP 的落地节点，未进行任何修改"}, nil
	}

	if err := s.saveNodeConfigMap(alias, configs); err != nil {
		return OperationResult{}, err
	}

	inputCount := len(entries)
	var message string
	if matchedOutboundCount == inputCount {
		if len(changed) == matchedOutboundCount {
			message = fmt.Sprintf("提交 %d 条落地已全部匹配成功（共更新 %d 个节点）", inputCount, len(changed))
		} else {
			message = fmt.Sprintf("提交 %d 条落地已全部匹配成功（共更新 %d 个节点，部分节点共享相同落地 IP）", inputCount, len(changed))
		}
	} else {
		message = fmt.Sprintf("提交 %d 条落地：成功匹配 %d 条（共更新 %d 个节点）", inputCount, matchedOutboundCount, len(changed))
		if len(failed) > 0 {
			message += fmt.Sprintf("，未匹配 %d 条 (%s)", len(failed), strings.Join(failed, ", "))
		}
	}
	return OperationResult{Success: true, Message: message, Count: len(changed), Items: append(changed, failed...)}, nil
}

func generateConfig(tag, inboundProtocol string, port int, password string, outboundProtocol string, outbound map[string]any, tlsEnabled bool, realityEnabled bool, realitySNI string) map[string]any {
	return generateConfigWithTag(tag, inboundProtocol, "::", port, password, outboundProtocol, outbound, tlsEnabled, realityEnabled, realitySNI)
}

func setNodeMetadata(config map[string]any, createdAt string) {
	metadata, _ := config["metadata"].(map[string]any)
	if metadata == nil {
		metadata = map[string]any{}
	}
	if asString(metadata["created_at"]) == "" {
		metadata["created_at"] = createdAt
	}
	config["metadata"] = metadata
}

func setNodeGroupMetadata(config map[string]any, groupName string) {
	groupName = strings.TrimSpace(groupName)
	if groupName == "" {
		return
	}
	metadata, _ := config["metadata"].(map[string]any)
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadata["group_name"] = groupName
	config["metadata"] = metadata
}

func markImportedMetadata(configs map[string]map[string]any, importedAt string) {
	for _, config := range configs {
		metadata, _ := config["metadata"].(map[string]any)
		if metadata == nil {
			metadata = map[string]any{}
		}
		if asString(metadata["created_at"]) == "" {
			metadata["created_at"] = importedAt
		}
		metadata["imported_at"] = importedAt
		config["metadata"] = metadata
	}
}

func resolvedNodeGroupName(prefix string, outbound map[string]any, fallback string) string {
	prefix = strings.TrimSpace(prefix)
	server := strings.TrimSpace(asString(outbound["server"]))
	if server == "" {
		server = strings.TrimSpace(fallback)
	}
	if server == "" {
		if prefix != "" {
			return prefix
		}
		return "node"
	}
	if prefix == "" {
		return server
	}
	return prefix + "-" + server
}

func defaultNodeNameBase(alias string, vps VPS) string {
	for _, value := range []string{vps.Address, vps.Domain, alias} {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return "node"
}

func multiIPNodeTag(prefix string, ip string, protocol string) string {
	prefix = strings.TrimSpace(prefix)
	ip = strings.TrimSpace(ip)
	if prefix == "" {
		protocol = strings.TrimSpace(protocol)
		if protocol == "" {
			return ip
		}
		return ip + "-" + protocol
	}
	return prefix + "-" + ip
}

func generateConfigWithTag(tag, inboundProtocol string, listenHost string, port int, password string, outboundProtocol string, outbound map[string]any, tlsEnabled bool, realityEnabled bool, realitySNI string) map[string]any {
	outTag := tag + "-out"
	if listenHost == "" {
		listenHost = "::"
	}
	inbound := map[string]any{"tag": tag, "type": inboundProtocol, "listen": listenHost, "listen_port": port}
	config := map[string]any{
		"log":       map[string]any{"disabled": true, "level": "info", "timestamp": true},
		"inbounds":  []any{inbound},
		"outbounds": []any{},
		"route":     map[string]any{"rules": []any{map[string]any{"inbound": []any{tag}, "outbound": outTag}}},
	}
	switch inboundProtocol {
	case "trojan":
		inbound["users"] = []any{map[string]any{"password": password}}
	case "vmess", "vless":
		user := map[string]any{"uuid": password}
		if inboundProtocol == "vless" && realityEnabled {
			user["flow"] = "xtls-rprx-vision"
		}
		inbound["users"] = []any{user}
	case "anytls":
		inbound["users"] = []any{map[string]any{"name": tag, "password": password}}
	case "socks":
		inbound["users"] = []any{map[string]any{"username": randomLetters(8), "password": randomLetters(8)}}
	}
	if realityEnabled && inboundProtocol == "vless" {
		if realitySNI == "" {
			realitySNI = "stock.adobe.com"
		}
		privateKey, publicKey := realityKeyPair()
		shortID := randomHex(8)
		inbound["tls"] = map[string]any{"enabled": true, "server_name": realitySNI, "reality": map[string]any{"enabled": true, "handshake": map[string]any{"server": realitySNI, "server_port": 443}, "private_key": privateKey, "short_id": []any{shortID}}}
		config["share"] = map[string]any{"reality_public_key": publicKey, "reality_short_id": shortID, "reality_fingerprint": "firefox"}
	} else if tlsEnabled && inboundProtocol != "vmess" && inboundProtocol != "socks" {
		tls := map[string]any{"enabled": true, "certificate_path": "/etc/sing-box/bin/tls.cer", "key_path": "/etc/sing-box/bin/tls.key"}
		if inboundProtocol == "anytls" {
			tls["server_name"] = "bing.com"
		}
		inbound["tls"] = tls
	}
	outbound["tag"] = outTag
	if outbound["type"] == nil {
		outbound["type"] = outboundProtocol
	}
	config["outbounds"] = []any{outbound}
	return config
}

func parseOutboundLines(text string, protocol string) []map[string]any {
	result := []map[string]any{}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if outbound, err := outboundFromShareLink(line); err == nil {
			result = append(result, normalizeOutboundForProtocol(outbound, protocol))
			continue
		}
		parts := strings.FieldsFunc(line, func(r rune) bool { return r == ':' || r == '|' || r == ',' || r == '\t' })
		if len(parts) < 2 {
			continue
		}
		item := outboundFromParts(protocol, parts)
		result = append(result, item)
	}
	return result
}

func defaultOutbound(protocol string) map[string]any {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	switch protocol {
	case "block":
		return map[string]any{"type": "block"}
	case "dns":
		return map[string]any{"type": "dns"}
	default:
		return map[string]any{"type": "direct"}
	}
}

func directOutboundForIP(ip string) map[string]any {
	outbound := map[string]any{"type": "direct"}
	if parsed := net.ParseIP(strings.TrimSpace(ip)); parsed != nil {
		if parsed.To4() != nil {
			outbound["inet4_bind_address"] = strings.TrimSpace(ip)
		} else {
			outbound["inet6_bind_address"] = strings.TrimSpace(ip)
		}
	}
	return outbound
}

func outboundFromParts(protocol string, parts []string) map[string]any {
	if protocol == "" {
		protocol = "socks"
	}
	item := map[string]any{"type": protocol, "server": parts[0], "server_port": asInt(parts[1])}
	switch protocol {
	case "socks", "http":
		if len(parts) > 2 && parts[2] != "" {
			item["username"] = parts[2]
		}
		if len(parts) > 3 && parts[3] != "" {
			item["password"] = parts[3]
		}
		if protocol == "socks" {
			item["network"] = "tcp"
		}
	case "shadowsocks":
		if len(parts) > 2 && parts[2] != "" {
			item["method"] = parts[2]
		} else {
			item["method"] = "2022-blake3-aes-128-gcm"
		}
		if len(parts) > 3 && parts[3] != "" {
			item["password"] = parts[3]
		}
	case "vmess", "vless":
		if len(parts) > 2 && parts[2] != "" {
			item["uuid"] = parts[2]
		}
		if protocol == "vmess" {
			item["security"] = "auto"
		}
	case "trojan", "anytls":
		if len(parts) > 2 && parts[2] != "" {
			item["password"] = parts[2]
		}
		if protocol == "anytls" || (len(parts) > 3 && parts[3] != "") {
			tls := map[string]any{"enabled": true}
			if len(parts) > 3 && parts[3] != "" {
				tls["server_name"] = parts[3]
			} else {
				tls["server_name"] = parts[0]
			}
			item["tls"] = tls
		}
	}
	return item
}

func normalizeOutboundForProtocol(outbound map[string]any, protocol string) map[string]any {
	if protocol == "" {
		return outbound
	}
	if strings.EqualFold(asString(outbound["type"]), protocol) {
		return outbound
	}
	outbound["type"] = protocol
	return outbound
}

func applyOutbound(config map[string]any, outbound map[string]any) {
	tag := extractNodeTag(config) + "-out"
	outbound["tag"] = tag
	outbounds, _ := config["outbounds"].([]any)
	if len(outbounds) == 0 {
		config["outbounds"] = []any{outbound}
	} else {
		outbounds[0] = outbound
		config["outbounds"] = outbounds
	}
	syncRouteOutboundTag(config, tag)
}

func findEditableOutboundIndex(config map[string]any) int {
	outbounds, _ := config["outbounds"].([]any)
	for index, raw := range outbounds {
		outbound, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		outType := strings.ToLower(asString(outbound["type"]))
		if outType == "direct" || outType == "block" || outType == "dns" {
			continue
		}
		if asString(outbound["server"]) != "" || asString(outbound["server_port"]) != "" || asString(outbound["port"]) != "" {
			return index
		}
	}
	return -1
}

func findMatchingOutboundIndex(config map[string]any, targetServer string) int {
	targetServer = normalizeServerAddress(targetServer)
	if targetServer == "" {
		return -1
	}
	outbounds, _ := config["outbounds"].([]any)
	for index, raw := range outbounds {
		outbound, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		outType := strings.ToLower(asString(outbound["type"]))
		if outType == "direct" || outType == "block" || outType == "dns" {
			continue
		}
		server := normalizeServerAddress(asString(outbound["server"]))
		if server != "" && strings.EqualFold(server, targetServer) {
			return index
		}
	}
	return -1
}

func normalizeServerAddress(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	return strings.ToLower(strings.TrimSpace(s))
}

func outboundAt(config map[string]any, index int) map[string]any {
	outbounds, _ := config["outbounds"].([]any)
	if index < 0 || index >= len(outbounds) {
		return map[string]any{}
	}
	outbound, _ := outbounds[index].(map[string]any)
	return outbound
}

func applyOutboundAt(config map[string]any, index int, input map[string]any) {
	outbounds, _ := config["outbounds"].([]any)
	if index < 0 || index >= len(outbounds) {
		applyOutbound(config, input)
		return
	}
	tag := extractNodeTag(config) + "-out"
	if current, ok := outbounds[index].(map[string]any); ok {
		if currentTag := asString(current["tag"]); currentTag != "" {
			tag = currentTag
		}
	}
	updated := cloneMap(input)
	updated["tag"] = tag
	outbounds[index] = updated
	config["outbounds"] = outbounds
	syncRouteOutboundTag(config, tag)
}

func syncRouteOutboundTag(config map[string]any, outTag string) {
	if outTag == "" {
		return
	}
	if route, ok := config["route"].(map[string]any); ok {
		if rules, ok := route["rules"].([]any); ok {
			for _, r := range rules {
				if rule, ok := r.(map[string]any); ok {
					rule["outbound"] = outTag
				}
			}
		}
	}
}

func firstFreePort(configs map[string]map[string]any, count int, start int) int {
	used := map[int]bool{}
	maxPort := 0
	for _, config := range configs {
		port := extractListenPort(config)
		if port > 0 {
			used[port] = true
			if port > maxPort {
				maxPort = port
			}
		}
	}
	candidate := nextStartPort(maxPort, start)
	if candidate > 0 && candidate+count-1 <= 65535 {
		return candidate
	}
	for port := start; port <= 65535-count+1; port++ {
		ok := true
		for i := 0; i < count; i++ {
			if used[port+i] {
				ok = false
				break
			}
		}
		if ok {
			return port
		}
	}
	return start
}

func nextStartPort(maxPort int, defaultStart int) int {
	if defaultStart <= 0 {
		defaultStart = 20000
	}
	if maxPort <= 0 {
		return defaultStart
	}
	next := maxPort + 1
	if next < defaultStart {
		return defaultStart
	}
	if next > 65535 {
		return 0
	}
	return next
}

func usedPortsFromConfigs(configs map[string]map[string]any) []int {
	ports := []int{}
	for _, config := range configs {
		port := extractListenPort(config)
		if port >= 1 && port <= 65535 {
			ports = append(ports, port)
		}
	}
	sort.Ints(ports)
	return ports
}

func maxListenPort(configs map[string]map[string]any) int {
	maxPort := 0
	for _, config := range configs {
		if port := extractListenPort(config); port > maxPort {
			maxPort = port
		}
	}
	return maxPort
}

func usedPortsInRange(configs map[string]map[string]any, start int, count int) []int {
	used := map[int]bool{}
	for _, port := range usedPortsFromConfigs(configs) {
		used[port] = true
	}
	conflicts := []int{}
	for port := start; port < start+count; port++ {
		if used[port] {
			conflicts = append(conflicts, port)
		}
	}
	return conflicts
}

func cleanMultiIPList(ips []string) []string {
	result := make([]string, 0, len(ips))
	seen := make(map[string]bool, len(ips))
	for _, item := range ips {
		ip := strings.TrimSpace(item)
		if ip == "" || seen[ip] {
			continue
		}
		seen[ip] = true
		result = append(result, ip)
	}
	return result
}

func uncreatedMultiIPs(ips []string, configs map[string]map[string]any) []string {
	clean := cleanMultiIPList(ips)
	created := createdMultiIPSet(configs)
	result := make([]string, 0, len(clean))
	for _, ip := range clean {
		if !created[ip] {
			result = append(result, ip)
		}
	}
	return result
}

func createdMultiIPSet(configs map[string]map[string]any) map[string]bool {
	result := map[string]bool{}
	for _, config := range configs {
		for _, ip := range nodeBoundIPs(config) {
			result[ip] = true
		}
	}
	return result
}

func nodeBoundIPs(config map[string]any) []string {
	seen := map[string]bool{}
	result := []string{}
	add := func(value any) {
		ip := strings.TrimSpace(asString(value))
		parsed := net.ParseIP(ip)
		if parsed == nil {
			return
		}
		ip = parsed.String()
		if ip == "" || seen[ip] {
			return
		}
		seen[ip] = true
		result = append(result, ip)
	}
	if inbounds, ok := config["inbounds"].([]any); ok {
		for _, item := range inbounds {
			if inbound, ok := item.(map[string]any); ok {
				add(inbound["listen"])
			}
		}
	}
	if outbounds, ok := config["outbounds"].([]any); ok {
		for _, item := range outbounds {
			if outbound, ok := item.(map[string]any); ok {
				add(outbound["inet4_bind_address"])
				add(outbound["inet6_bind_address"])
			}
		}
	}
	tag := extractNodeTag(config)
	if isPlainIPTag(tag) {
		add(tag)
	} else if parts := strings.Split(tag, "-"); len(parts) > 0 {
		add(parts[len(parts)-1])
	}
	return result
}

func extractNodeTag(config map[string]any) string {
	if inbounds, ok := config["inbounds"].([]any); ok && len(inbounds) > 0 {
		if inbound, ok := inbounds[0].(map[string]any); ok {
			return asString(inbound["tag"])
		}
	}
	return ""
}

func extractListenPort(config map[string]any) int {
	if inbounds, ok := config["inbounds"].([]any); ok && len(inbounds) > 0 {
		if inbound, ok := inbounds[0].(map[string]any); ok {
			return asInt(inbound["listen_port"])
		}
	}
	return 0
}

var (
	tagIPSuffixRegex    = regexp.MustCompile(`^(.*?)[-_](\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})(:\d+)?$`)
	tagNumSuffixRegex   = regexp.MustCompile(`^(.*?)(?:--|[-_])\d+$`)
	tagProtoSuffixRegex = regexp.MustCompile(`^(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})-[a-zA-Z0-9]+$`)
)

func extractGroupFromTag(tag string, createdAt string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	if isPlainIPTag(tag) {
		if createdAt != "" {
			return createdAt
		}
		return tag
	}
	if m := tagIPSuffixRegex.FindStringSubmatch(tag); len(m) > 1 && strings.TrimSpace(m[1]) != "" {
		return strings.TrimSpace(m[1])
	}
	if m := tagNumSuffixRegex.FindStringSubmatch(tag); len(m) > 1 && strings.TrimSpace(m[1]) != "" {
		return strings.TrimSpace(m[1])
	}
	if m := tagProtoSuffixRegex.FindStringSubmatch(tag); len(m) > 1 {
		if createdAt != "" {
			return createdAt
		}
		return strings.TrimSpace(m[1])
	}
	return tag
}

func extractGroupName(config map[string]any) string {
	if groupName := metadataGroupName(config); groupName != "" {
		return groupName
	}
	tag := extractNodeTag(config)
	return extractGroupFromTag(tag, metadataCreatedAt(config))
}

func resolveTargetGroupName(configs map[string]map[string]any, group string) string {
	group = strings.TrimSpace(group)
	if group == "" {
		return ""
	}
	for _, config := range configs {
		if strings.EqualFold(extractGroupName(config), group) {
			return group
		}
	}
	for _, config := range configs {
		if strings.EqualFold(metadataGroupName(config), group) {
			return group
		}
	}
	for filename, config := range configs {
		tag := extractNodeTag(config)
		if strings.EqualFold(tag, group) || strings.EqualFold(filename, group) || strings.EqualFold(strings.TrimSuffix(filename, ".json"), group) {
			if g := extractGroupName(config); g != "" {
				return g
			}
		}
	}
	return group
}

func nodeMatchesGroup(config map[string]any, group string) bool {
	group = strings.TrimSpace(group)
	if group == "" {
		return false
	}
	if strings.EqualFold(extractGroupName(config), group) {
		return true
	}
	if strings.EqualFold(metadataGroupName(config), group) {
		return true
	}
	if created := metadataCreatedAt(config); created != "" && strings.EqualFold(created, group) {
		return true
	}
	return strings.EqualFold(extractNodeTag(config), group)
}

func isPlainIPTag(tag string) bool {
	parsed := net.ParseIP(strings.TrimSpace(tag))
	return parsed != nil && parsed.To4() != nil
}

func metadataCreatedAt(config map[string]any) string {
	metadata, _ := config["metadata"].(map[string]any)
	return asString(metadata["created_at"])
}

func metadataGroupName(config map[string]any) string {
	metadata, _ := config["metadata"].(map[string]any)
	return strings.TrimSpace(asString(metadata["group_name"]))
}

func safeFileName(value string) string {
	re := regexp.MustCompile(`[\\/:*?"<>|\s]+`)
	return strings.Trim(re.ReplaceAllString(value, "-"), "-")
}

func appendSlice(dst any, src any) []any {
	result, _ := dst.([]any)
	if items, ok := src.([]any); ok {
		return append(result, items...)
	}
	return result
}

func mustJSON(value any) json.RawMessage {
	data, _ := json.Marshal(value)
	return data
}

func cloneMap(input map[string]any) map[string]any {
	output := map[string]any{}
	for k, v := range input {
		output[k] = v
	}
	return output
}

func randomUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func randomHex(size int) string {
	b := make([]byte, size)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomLetters(size int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if size <= 0 {
		size = 8
	}
	b := make([]byte, size)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b)
}

func realityKeyPair() (string, string) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", ""
	}
	privateKey := base64.RawURLEncoding.EncodeToString(key.Bytes())
	publicKey := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	return privateKey, publicKey
}

func realityPublicKeyFromPrivate(privateKey string) string {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(privateKey))
	if err != nil {
		return ""
	}
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
}
