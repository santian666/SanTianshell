package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (s *Service) loadNodeConfigMap(alias string) (map[string]map[string]any, error) {
	path := filepath.Join(s.dataDir, "sbconfig.json")
	s.nodeConfigMu.RLock()
	defer s.nodeConfigMu.RUnlock()

	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]map[string]any{}, nil
		}
		return nil, err
	}
	signature := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())

	s.nodeCacheMu.Lock()
	var aliasRawMap map[string]json.RawMessage
	cachedHit := signature == s.sbConfigRawSignature && s.sbConfigRawByAlias != nil
	if cachedHit {
		aliasRawMap = s.sbConfigRawByAlias[alias]
	}
	s.nodeCacheMu.Unlock()

	if !cachedHit {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				return map[string]map[string]any{}, nil
			}
			return nil, readErr
		}
		var parsed map[string]struct {
			Nodes map[string]json.RawMessage `json:"nodes_configs"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, err
		}
		byAlias := make(map[string]map[string]json.RawMessage, len(parsed))
		for k, v := range parsed {
			byAlias[k] = v.Nodes
		}
		s.nodeCacheMu.Lock()
		s.sbConfigRawSignature = signature
		s.sbConfigRawByAlias = byAlias
		aliasRawMap = byAlias[alias]
		s.nodeCacheMu.Unlock()
	}

	if len(aliasRawMap) == 0 {
		return map[string]map[string]any{}, nil
	}
	out := make(map[string]map[string]any, len(aliasRawMap))
	for fname, rawCfg := range aliasRawMap {
		var cfg map[string]any
		if err := json.Unmarshal(rawCfg, &cfg); err != nil {
			return nil, err
		}
		out[fname] = cfg
	}
	return out, nil
}

func (s *Service) saveNodeConfigMap(alias string, configs map[string]map[string]any) error {
	s.nodeConfigMu.Lock()
	defer s.nodeConfigMu.Unlock()

	path := filepath.Join(s.dataDir, "sbconfig.json")
	raw := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil {
		if len(bytes.TrimSpace(data)) == 0 {
			return errors.New("读取 sbconfig.json 失败: 文件为空")
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("读取 sbconfig.json 失败: %w", err)
		}
		if raw == nil {
			return errors.New("读取 sbconfig.json 失败: 根对象无效")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	current, _ := raw[alias].(map[string]any)
	if current == nil {
		current = map[string]any{}
	}
	current["nodes_configs"] = configs
	current["metadata"] = map[string]any{
		"server_actual_file_count":       len(configs),
		"all_json_reported_file_count":   len(configs),
		"last_successful_sync_timestamp": time.Now().UTC().Format(time.RFC3339Nano),
	}
	raw[alias] = current
	if err := writeJSON(path, raw); err != nil {
		return err
	}
	s.invalidateNodeCache()
	return nil
}

func (s *Service) renameNodeConfigAlias(oldAlias string, newAlias string) error {
	oldAlias = strings.TrimSpace(oldAlias)
	newAlias = strings.TrimSpace(newAlias)
	if oldAlias == "" || newAlias == "" || strings.EqualFold(oldAlias, newAlias) {
		return nil
	}
	s.nodeConfigMu.Lock()
	defer s.nodeConfigMu.Unlock()

	path := filepath.Join(s.dataDir, "sbconfig.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	raw := map[string]any{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
	}
	oldKey := ""
	for key := range raw {
		if strings.EqualFold(key, oldAlias) {
			oldKey = key
			break
		}
	}
	if oldKey == "" {
		return nil
	}
	oldValue := raw[oldKey]
	newKey := ""
	for key := range raw {
		if strings.EqualFold(key, newAlias) {
			newKey = key
			break
		}
	}
	if newKey != "" && newKey != oldKey {
		merged, err := mergeNodeConfigGroups(raw[newKey], oldValue)
		if err != nil {
			return err
		}
		raw[newKey] = merged
		delete(raw, oldKey)
		if err := writeJSON(path, raw); err != nil {
			return err
		}
		s.invalidateNodeCache()
		return nil
	}
	raw[newAlias] = oldValue
	delete(raw, oldKey)
	if err := writeJSON(path, raw); err != nil {
		return err
	}
	s.invalidateNodeCache()
	return nil
}

func mergeNodeConfigGroups(target any, source any) (map[string]any, error) {
	targetMap, _ := target.(map[string]any)
	if targetMap == nil {
		targetMap = map[string]any{}
	}
	sourceMap, _ := source.(map[string]any)
	if sourceMap == nil {
		return targetMap, nil
	}
	targetNodes, _ := targetMap["nodes_configs"].(map[string]any)
	if targetNodes == nil {
		targetNodes = map[string]any{}
	}
	sourceNodes, _ := sourceMap["nodes_configs"].(map[string]any)
	for name, config := range sourceNodes {
		if _, exists := targetNodes[name]; exists {
			return nil, fmt.Errorf("节点文件名冲突，无法合并: %s", name)
		}
		targetNodes[name] = config
	}
	targetMap["nodes_configs"] = targetNodes
	targetMap["metadata"] = map[string]any{
		"server_actual_file_count":       len(targetNodes),
		"all_json_reported_file_count":   len(targetNodes),
		"last_successful_sync_timestamp": time.Now().UTC().Format(time.RFC3339Nano),
	}
	return targetMap, nil
}

func buildAllJSON(configs map[string]map[string]any) []byte {
	all := map[string]any{
		"log":       map[string]any{"disabled": false, "level": "warn", "output": "/var/log/sing-box/sing-box.log", "timestamp": true},
		"inbounds":  []any{},
		"outbounds": []any{},
		"route": map[string]any{
			"rules": []any{},
		},
	}
	names := make([]string, 0, len(configs))
	for name := range configs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		config := runtimeConfig(configs[name])
		all["inbounds"] = appendSlice(all["inbounds"], config["inbounds"])
		all["outbounds"] = appendSlice(all["outbounds"], config["outbounds"])
		if route, ok := config["route"].(map[string]any); ok {
			all["route"].(map[string]any)["rules"] = appendSlice(all["route"].(map[string]any)["rules"], route["rules"])
		}
	}
	data, _ := json.Marshal(all)
	return data
}

func runtimeConfig(config map[string]any) map[string]any {
	clone := cloneMap(config)
	delete(clone, "share")
	delete(clone, "metadata")
	return clone
}

func splitAllJSON(content []byte) (map[string]map[string]any, error) {
	var all map[string]any
	if err := json.Unmarshal(content, &all); err != nil {
		return nil, err
	}
	inbounds, _ := all["inbounds"].([]any)
	outbounds, _ := all["outbounds"].([]any)
	route, _ := all["route"].(map[string]any)
	rules, _ := route["rules"].([]any)

	outboundByTag := map[string]any{}
	for _, item := range outbounds {
		if outbound, ok := item.(map[string]any); ok {
			tag := asString(outbound["tag"])
			if tag != "" {
				outboundByTag[tag] = outbound
			}
		}
	}
	routeByInbound := map[string]string{}
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			continue
		}
		outTag := asString(rule["outbound"])
		if inboundList, ok := rule["inbound"].([]any); ok {
			for _, inbound := range inboundList {
				routeByInbound[asString(inbound)] = outTag
			}
		}
	}

	configs := map[string]map[string]any{}
	for _, item := range inbounds {
		inbound, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tag := asString(inbound["tag"])
		if tag == "" {
			continue
		}
		outTag := routeByInbound[tag]
		node := map[string]any{
			"log":      map[string]any{"disabled": true, "level": "info", "timestamp": true},
			"inbounds": []any{inbound},
			"route":    map[string]any{"rules": []any{map[string]any{"inbound": []any{tag}, "outbound": outTag}}},
		}
		if outbound, ok := outboundByTag[outTag]; ok {
			node["outbounds"] = []any{outbound}
		} else {
			node["outbounds"] = []any{map[string]any{"tag": outTag, "type": "direct"}}
		}
		configs[strings.ToLower(safeFileName(tag))+".json"] = node
	}
	return configs, nil
}

func parseNodeConfigText(text string) (map[string]map[string]any, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("JSON 内容不能为空")
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &root); err != nil {
		return nil, fmt.Errorf("JSON 格式错误: %w", err)
	}
	if _, ok := root["inbounds"]; ok {
		configs, err := splitAllJSON([]byte(text))
		if err != nil {
			return nil, fmt.Errorf("all.json 解析失败: %w", err)
		}
		return configs, nil
	}
	if nodesRaw, ok := root["nodes_configs"]; ok {
		var wrapped map[string]map[string]any
		if err := json.Unmarshal(nodesRaw, &wrapped); err != nil {
			return nil, fmt.Errorf("nodes_configs 解析失败: %w", err)
		}
		return wrapped, nil
	}
	var configs map[string]map[string]any
	if err := json.Unmarshal([]byte(text), &configs); err != nil {
		return nil, errors.New("备份文件格式不支持")
	}
	return configs, nil
}

func validateNodeConfigMap(configs map[string]map[string]any) error {
	if len(configs) == 0 {
		return errors.New("节点配置不能为空")
	}
	ports := map[int]string{}
	tags := map[string]string{}
	for filename, config := range configs {
		if strings.TrimSpace(filename) == "" {
			return errors.New("节点文件名不能为空")
		}
		if config == nil {
			return fmt.Errorf("节点 %s 配置不能为空", filename)
		}
		tag := extractNodeTag(config)
		if tag == "" {
			return fmt.Errorf("节点 %s 缺少 inbound tag", filename)
		}
		if previous := tags[tag]; previous != "" {
			return fmt.Errorf("节点标签重复: %s (%s / %s)", tag, previous, filename)
		}
		tags[tag] = filename
		port := extractListenPort(config)
		if port <= 0 || port > 65535 {
			return fmt.Errorf("节点 %s 入站端口无效: %d", filename, port)
		}
		if previous := ports[port]; previous != "" {
			return fmt.Errorf("入站端口重复: %d (%s / %s)", port, previous, filename)
		}
		ports[port] = filename
	}
	return nil
}

func restoreLocalShareMetadata(configs map[string]map[string]any, existing map[string]map[string]any) {
	shareByTag := map[string]map[string]any{}
	metadataByTag := map[string]map[string]any{}
	for _, config := range existing {
		tag := extractNodeTag(config)
		if tag == "" {
			continue
		}
		if share, ok := config["share"].(map[string]any); ok && len(share) > 0 {
			shareByTag[tag] = cloneMap(share)
		}
		if metadata, ok := config["metadata"].(map[string]any); ok && len(metadata) > 0 {
			metadataByTag[tag] = cloneMap(metadata)
		}
	}
	for filename, config := range configs {
		var oldMetadata map[string]any
		if old, ok := existing[filename]; ok {
			if metadata, ok := old["metadata"].(map[string]any); ok && len(metadata) > 0 {
				oldMetadata = cloneMap(metadata)
			}
		}
		if oldMetadata == nil {
			oldMetadata = metadataByTag[extractNodeTag(config)]
		}

		curMetadata, hasCurMeta := config["metadata"].(map[string]any)
		if oldMetadata != nil && len(oldMetadata) > 0 {
			if hasCurMeta && len(curMetadata) > 0 {
				merged := cloneMap(oldMetadata)
				for k, v := range curMetadata {
					if str, isStr := v.(string); isStr {
						if strings.TrimSpace(str) != "" {
							merged[k] = v
						}
					} else if v != nil {
						merged[k] = v
					}
				}
				config["metadata"] = merged
			} else {
				config["metadata"] = cloneMap(oldMetadata)
			}
		} else if !hasCurMeta || len(curMetadata) == 0 {
			config["metadata"] = map[string]any{
				"created_at": time.Now().UTC().Format(time.RFC3339Nano),
			}
		} else {
			if asString(curMetadata["created_at"]) == "" {
				curMetadata["created_at"] = time.Now().UTC().Format(time.RFC3339Nano)
				config["metadata"] = curMetadata
			}
		}

		if share, ok := config["share"].(map[string]any); ok && len(share) > 0 {
			continue
		}
		var oldShare map[string]any
		if old, ok := existing[filename]; ok {
			if share, ok := old["share"].(map[string]any); ok && len(share) > 0 {
				oldShare = cloneMap(share)
			}
		}
		if oldShare == nil {
			oldShare = shareByTag[extractNodeTag(config)]
		}
		if share := realityShareFromConfig(config, oldShare); len(share) > 0 {
			config["share"] = share
		}
	}
}

func realityShareFromConfig(config map[string]any, fallback map[string]any) map[string]any {
	inbounds, _ := config["inbounds"].([]any)
	if len(inbounds) == 0 {
		return nil
	}
	inbound, _ := inbounds[0].(map[string]any)
	if !strings.EqualFold(asString(inbound["type"]), "vless") {
		return nil
	}
	tls, _ := inbound["tls"].(map[string]any)
	reality, _ := tls["reality"].(map[string]any)
	privateKey := asString(reality["private_key"])
	if privateKey == "" {
		return nil
	}
	publicKey := asString(fallback["reality_public_key"])
	if derived := realityPublicKeyFromPrivate(privateKey); derived != "" {
		publicKey = derived
	}
	shortID := firstNonEmpty(firstRealityShortID(reality["short_id"]), asString(fallback["reality_short_id"]))
	if publicKey == "" || shortID == "" {
		return nil
	}
	return map[string]any{
		"reality_public_key":  publicKey,
		"reality_short_id":    shortID,
		"reality_fingerprint": firstNonEmpty(asString(fallback["reality_fingerprint"]), "firefox"),
	}
}

func firstRealityShortID(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		if len(v) > 0 {
			return asString(v[0])
		}
	}
	return ""
}
