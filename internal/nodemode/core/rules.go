package core

import (
	"encoding/json"
	"errors"
	"strings"
)

type RuleGroup struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Rules       []string `json:"rules"`
	Builtin     bool     `json:"builtin"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

func (s *Service) GetRuleGroups() ([]RuleGroup, error) {
	db, release, err := s.acquireDB()
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := db.Query(`select id,name,coalesce(description,''),coalesce(rules,'[]'),coalesce(builtin,0),coalesce(created_at,''),coalesce(updated_at,'') from route_rule_groups order by builtin desc,name asc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []RuleGroup{}
	for rows.Next() {
		var item RuleGroup
		var rulesText string
		var builtin int
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &rulesText, &builtin, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(rulesText), &item.Rules)
		item.Builtin = builtin == 1
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Service) SaveRuleGroup(group RuleGroup) error {
	group.Name = strings.TrimSpace(group.Name)
	if group.Name == "" {
		return errors.New("规则组名称不能为空")
	}
	group.Rules = cleanRules(group.Rules)
	if len(group.Rules) == 0 {
		return errors.New("规则不能为空")
	}
	db, release, err := s.acquireDB()
	if err != nil {
		return err
	}
	defer release()
	data, _ := json.Marshal(group.Rules)
	_, err = db.Exec(`insert into route_rule_groups(name,description,rules,builtin,created_at,updated_at) values(?,?,?,?,?,?)
		on conflict(name) do update set description=excluded.description,rules=excluded.rules,updated_at=excluded.updated_at`,
		group.Name, group.Description, string(data), boolInt(group.Builtin), nowText(), nowText())
	return err
}

func (s *Service) DeleteRuleGroup(name string) error {
	name = strings.TrimSpace(name)
	db, release, err := s.acquireDB()
	if err != nil {
		return err
	}
	defer release()
	var builtin int
	_ = db.QueryRow(`select coalesce(builtin,0) from route_rule_groups where name=?`, name).Scan(&builtin)
	if builtin == 1 {
		return errors.New("内置规则组不能删除")
	}
	_, err = db.Exec(`delete from route_rule_groups where name=?`, name)
	return err
}

func (s *Service) ApplyRuleGroup(alias string, filenames []string, ruleName string, action string) (OperationResult, error) {
	rules, err := s.findRuleGroupRules(ruleName)
	if err != nil {
		return OperationResult{}, err
	}
	unlock := s.lockNodeConfigAliases(alias)
	defer unlock()
	configs, err := s.loadNodeConfigMap(alias)
	if err != nil {
		return OperationResult{}, err
	}
	target := map[string]bool{}
	for _, filename := range filenames {
		target[filename] = true
	}
	changed := []string{}
	for filename, config := range configs {
		if len(target) > 0 && !target[filename] {
			continue
		}
		if applyRulesToConfig(config, ruleName, rules, action) {
			configs[filename] = config
			changed = append(changed, filename)
		}
	}
	if err := s.saveNodeConfigMap(alias, configs); err != nil {
		return OperationResult{}, err
	}
	return OperationResult{Success: true, Message: "规则组处理完成", Count: len(changed), Items: changed}, nil
}

func (s *Service) findRuleGroupRules(name string) ([]string, error) {
	groups, err := s.GetRuleGroups()
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		if strings.EqualFold(group.Name, name) {
			return group.Rules, nil
		}
	}
	return nil, errors.New("规则组不存在")
}

func applyRulesToConfig(config map[string]any, ruleName string, rules []string, action string) bool {
	route, _ := config["route"].(map[string]any)
	if route == nil {
		route = map[string]any{}
		config["route"] = route
	}
	rawRules, _ := route["rules"].([]any)
	tag := "rule_group:" + ruleName
	filtered := []any{}
	for _, raw := range rawRules {
		if rule, ok := raw.(map[string]any); ok && asString(rule["tag"]) == tag {
			continue
		}
		filtered = append(filtered, raw)
	}
	if action == "remove" {
		route["rules"] = filtered
		return len(filtered) != len(rawRules)
	}
	for _, ruleLine := range rules {
		filtered = append(filtered, map[string]any{"tag": tag, "domain_suffix": []any{ruleLine}, "outbound": "direct"})
	}
	route["rules"] = filtered
	return true
}

func cleanRules(rules []string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, rule := range rules {
		rule = strings.TrimSpace(rule)
		if rule != "" && !seen[rule] {
			seen[rule] = true
			result = append(result, rule)
		}
	}
	return result
}

func splitLines(text string) []string {
	result := []string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}

func groupFromTag(tag string) string {
	return tag
}
