package core

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunMiddleAccelerationAnyTLS(t *testing.T) {
	input := strings.Join([]string{
		"anytls://2189856b-0da2-47c8-b508-a2318ff6a6c4@203.0.113.10:20000?allowInsecure=1&insecure=1&security=tls&sni=203.0.113.10#123-1",
		"anytls://5d1eefb4-3a03-4c7d-8327-fb4690dfb8bd@203.0.113.10:20001?allowInsecure=1&insecure=1&security=tls&sni=203.0.113.10#123-2",
		"anytls://55cfd998-2ca4-49a6-b69a-00439ca5ab9e@203.0.113.10:20002?allowInsecure=1&insecure=1&security=tls&sni=203.0.113.10#123-3",
		"anytls://f6d4e2a5-eeca-42e9-8e43-50792d8052dd@203.0.113.10:20003?allowInsecure=1&insecure=1&security=tls&sni=203.0.113.10#123-4",
	}, "\n")
	nameToPort := map[string]int{"123-1": 52434, "123-2": 52435, "123-3": 52436, "123-4": 52437}
	var imported string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"token"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/devicegroup":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":[{"id":7,"type":"DeviceGroupType_Inbound","name":"entry"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/user/forward/batch_create":
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("批量导入请求解析失败：%v", err)
			}
			imported = body["content"].(string)
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":null}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/forward":
			items := make([]map[string]interface{}, 0, len(nameToPort))
			sourcePorts := map[string]string{"123-1": "20000", "123-2": "20001", "123-3": "20002", "123-4": "20003"}
			for name, port := range nameToPort {
				config, _ := json.Marshal(map[string]interface{}{"dest": []string{"203.0.113.10:" + sourcePorts[name]}})
				items = append(items, map[string]interface{}{
					"id":              port,
					"name":            name,
					"listen_port":     port,
					"status":          "ForwardRuleStatus_Normal",
					"device_group_in": 7,
					"config":          string(config),
				})
			}
			resp, _ := json.Marshal(map[string]interface{}{
				"code": 0,
				"msg":  "ok",
				"data": items,
			})
			_, _ = w.Write(resp)
		default:
			t.Fatalf("未预期请求：%s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	service := &Service{}
	result, err := service.RunMiddleAcceleration(MiddleAccelerationRequest{
		RelayURL:     server.URL,
		Username:     "user",
		Password:     "pass",
		EntryID:      "7",
		MiddleDomain: "s.tiktokbusiness.io",
		InputText:    input,
		MaxRetry:     1,
	})
	if err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	if !result.Success {
		t.Fatalf("结果未成功：%s\n日志：%s", result.Message, strings.Join(result.Logs, "\n"))
	}
	wantImport := strings.Join([]string{
		"123-1##203.0.113.10#20000",
		"123-2##203.0.113.10#20001",
		"123-3##203.0.113.10#20002",
		"123-4##203.0.113.10#20003",
	}, "\n")
	if imported != wantImport {
		t.Fatalf("批量规则不一致\nwant:\n%s\ngot:\n%s", wantImport, imported)
	}
	for _, expected := range []string{
		"anytls://2189856b-0da2-47c8-b508-a2318ff6a6c4@s.tiktokbusiness.io:52434",
		"anytls://5d1eefb4-3a03-4c7d-8327-fb4690dfb8bd@s.tiktokbusiness.io:52435",
		"anytls://55cfd998-2ca4-49a6-b69a-00439ca5ab9e@s.tiktokbusiness.io:52436",
		"anytls://f6d4e2a5-eeca-42e9-8e43-50792d8052dd@s.tiktokbusiness.io:52437",
	} {
		if !strings.Contains(result.Output, expected) {
			t.Fatalf("输出缺少：%s\n实际输出：\n%s", expected, result.Output)
		}
	}
}

func TestRunMiddleAccelerationPreservesPasswordWhitespace(t *testing.T) {
	var gotPassword string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("登录请求解析失败：%v", err)
		}
		gotPassword = body["password"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":1,"msg":"测试结束","data":null}`))
	}))
	defer server.Close()

	service := &Service{}
	_, err := service.RunMiddleAcceleration(MiddleAccelerationRequest{
		RelayURL:     server.URL,
		Username:     "user",
		Password:     " pass with spaces ",
		EntryID:      "7",
		MiddleDomain: "relay.example.com",
		InputText:    "anytls://token@203.0.113.10:20000#test",
		MaxRetry:     1,
	})
	if err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	if gotPassword != " pass with spaces " {
		t.Fatalf("密码被意外修改：%q", gotPassword)
	}
}

func TestMiddleStatusRetryDelay(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{attempt: 1, want: 0},
		{attempt: 2, want: 2 * time.Second},
		{attempt: 3, want: 5 * time.Second},
		{attempt: 4, want: 10 * time.Second},
	}
	for _, item := range cases {
		if got := middleStatusRetryDelay(item.attempt); got != item.want {
			t.Fatalf("第 %d 次重试等待错误：want %s, got %s", item.attempt, item.want, got)
		}
	}
}

func TestMiddleExcelRoundTripAndOutputColumns(t *testing.T) {
	inputRows := [][]string{
		{"名称", "网络链接", "二维码"},
		{"节点一", "socks5://user:pass@127.0.0.1:1080", "扫码"},
		{"节点二", "http://127.0.0.1:8080", "扫码"},
	}
	data, err := buildSimpleXLSX(inputRows, nil)
	if err != nil {
		t.Fatalf("生成测试 Excel 失败：%v", err)
	}
	rows, err := readXLSXRows(data)
	if err != nil {
		t.Fatalf("读取测试 Excel 失败：%v", err)
	}
	if len(rows) != 3 || findColumn(rows[0], "网络链接") != 1 || rows[2][1] != inputRows[2][1] {
		t.Fatalf("Excel 往返数据不一致：%#v", rows)
	}

	outputRows, images := buildMiddleExcelRows(rows, 1, map[int]string{1: "socks5://relay.example.com:20001"})
	if findColumn(outputRows[0], "中转链接") != 2 || findColumn(outputRows[0], "中转二维码") != 4 {
		t.Fatalf("中转列位置错误：%#v", outputRows[0])
	}
	if outputRows[1][2] != "socks5://relay.example.com:20001" || outputRows[2][2] != "" {
		t.Fatalf("中转结果未写入对应行：%#v", outputRows)
	}
	if len(images) != 3 {
		t.Fatalf("二维码数量错误：want 3, got %d", len(images))
	}
}

func TestMiddlePlainProxyParsingAndReplacement(t *testing.T) {
	cases := []struct {
		input  string
		output string
	}{
		{input: "203.0.113.10:1080", output: "relay.example.com:20001"},
		{input: "203.0.113.10:1080:user:pass:with:colon", output: "relay.example.com:20001:user:pass:with:colon"},
		{input: "[2001:db8::1]:1080:user:pass", output: "relay.example.com:20001:user:pass"},
	}
	for _, item := range cases {
		node, err := parseMiddleNodeLink(item.input)
		if err != nil {
			t.Fatalf("解析 %q 失败：%v", item.input, err)
		}
		got, err := replaceMiddleNodeEndpoint(node, "relay.example.com", 20001)
		if err != nil {
			t.Fatalf("替换 %q 失败：%v", item.input, err)
		}
		if got != item.output {
			t.Fatalf("替换结果错误：want %q, got %q", item.output, got)
		}
	}
}

func TestRunMiddleAccelerationReuseExisting(t *testing.T) {
	input := strings.Join([]string{
		"anytls://token1@203.0.113.10:20000#node-1",
		"anytls://token2@203.0.113.10:20001#node-2",
	}, "\n")
	var batchCreateCalled bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"token"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/devicegroup":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":[{"id":7,"type":"DeviceGroupType_Inbound","name":"entry"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/user/forward/batch_create":
			batchCreateCalled = true
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":null}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/forward":
			// 后台已经存在 node-1 和 node-2 的正常规则
			c1, _ := json.Marshal(map[string]interface{}{"dest": []string{"203.0.113.10:20000"}})
			c2, _ := json.Marshal(map[string]interface{}{"dest": []string{"203.0.113.10:20001"}})
			items := []map[string]interface{}{
				{"id": 101, "name": "node-1", "listen_port": 31001, "status": "ForwardRuleStatus_Normal", "device_group_in": 7, "config": string(c1)},
				{"id": 102, "name": "node-2", "listen_port": 31002, "status": "ForwardRuleStatus_Normal", "device_group_in": 7, "config": string(c2)},
			}
			resp, _ := json.Marshal(map[string]interface{}{"code": 0, "msg": "ok", "data": items})
			_, _ = w.Write(resp)
		default:
			t.Fatalf("未预期请求：%s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	service := &Service{}
	result, err := service.RunMiddleAcceleration(MiddleAccelerationRequest{
		RelayURL:      server.URL,
		Username:      "user",
		Password:      "pass",
		EntryID:       "7",
		MiddleDomain:  "relay.example.com",
		InputText:     input,
		MaxRetry:      1,
		ReuseExisting: true,
	})
	if err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	if !result.Success {
		t.Fatalf("执行未成功：%s", result.Message)
	}
	if batchCreateCalled {
		t.Fatal("全部规则均已有正常规则，不应该再调用 batch_create 创建重复规则")
	}
	if !strings.Contains(result.Output, "anytls://token1@relay.example.com:31001") {
		t.Fatalf("输出未正确复用 node-1 端口 31001: %s", result.Output)
	}
	if !strings.Contains(result.Output, "anytls://token2@relay.example.com:31002") {
		t.Fatalf("输出未正确复用 node-2 端口 31002: %s", result.Output)
	}
}

func TestFindNodeLinkColumnSmartMatching(t *testing.T) {
	// 测试场景 1: "节点链接" 表头
	rows1 := [][]string{
		{"序号", "节点链接", "备注"},
		{"1", "vmess://eyJhZGQiOiIxLjEuMS4xIiwicG9ydCI6NDQzfQ==", "香港"},
	}
	col1, err := findNodeLinkColumn(rows1, nil)
	if err != nil || col1 != 1 {
		t.Fatalf("匹配“节点链接”失败: col=%d, err=%v", col1, err)
	}

	// 测试场景 2: "URL" 表头
	rows2 := [][]string{
		{"URL", "地区"},
		{"socks5://1.2.3.4:1080", "日本"},
	}
	col2, err := findNodeLinkColumn(rows2, nil)
	if err != nil || col2 != 0 {
		t.Fatalf("匹配“URL”失败: col=%d, err=%v", col2, err)
	}

	// 测试场景 3: 表头没有标准关键字，但内容嗅探到协议链接
	rows3 := [][]string{
		{"ColA", "ColB", "ColC"},
		{"abc", "trojan://pass@1.2.3.4:443", "other"},
		{"def", "vmess://eyJhZGQiOiIyLjIuMi4yIiwicG9ydCI6NDQzfQ==", "other2"},
	}
	col3, err := findNodeLinkColumn(rows3, nil)
	if err != nil || col3 != 1 {
		t.Fatalf("内容嗅探识别链接列失败: col=%d, err=%v", col3, err)
	}
}

func TestSanitizeYixunRuleNameAndMatching(t *testing.T) {
	raw := "HK#01\r\n优质节点\t测试  # Reality"
	want := "HK-01 优质节点 测试 - Reality"
	got := sanitizeYixunRuleName(raw)
	if got != want {
		t.Fatalf("清洗节点名称不符：want %q, got %q", want, got)
	}

	// 验证 ruleMatches 能够通过 cleanNodeName 正常匹配
	node := middleNodeLink{
		Name: "US#01-节点",
		Host: "198.51.100.1",
		Port: 443,
	}
	destConfig, _ := json.Marshal(map[string]interface{}{"dest": []string{"198.51.100.1:443"}})
	rule := yixunRule{
		ID:            88,
		Name:          "US-01-节点", // 易巡后台已被清洗为 -
		ListenPort:    50001,
		DeviceGroupIn: 7,
		Config:        string(destConfig),
	}
	if !ruleMatches(7, node, rule) {
		t.Fatal("ruleMatches 未能正确匹配经清洗后的节点规则名称")
	}
}

func TestRunMiddleAccelerationChunkedBatch(t *testing.T) {
	// 构造 30 个待建节点，验证自动分批为 2 批 (25 + 5)
	var links []string
	for i := 1; i <= 30; i++ {
		links = append(links, fmt.Sprintf("socks5://198.51.100.%d:%d#Node#%d", i, 1000+i, i))
	}
	input := strings.Join(links, "\n")

	var batchCounts []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"token"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/devicegroup":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":[{"id":7,"type":"DeviceGroupType_Inbound","name":"entry"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/user/forward/batch_create":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			content := body["content"].(string)
			lines := strings.Split(strings.TrimSpace(content), "\n")
			batchCounts = append(batchCounts, len(lines))
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":null}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/forward":
			var items []map[string]interface{}
			for i := 1; i <= 30; i++ {
				c, _ := json.Marshal(map[string]interface{}{"dest": []string{fmt.Sprintf("198.51.100.%d:%d", i, 1000+i)}})
				items = append(items, map[string]interface{}{
					"id":              3000 + i,
					"name":            fmt.Sprintf("Node-%d", i),
					"listen_port":     40000 + i,
					"status":          "ForwardRuleStatus_Normal",
					"device_group_in": 7,
					"config":          string(c),
				})
			}
			resp, _ := json.Marshal(map[string]interface{}{
				"code": 0,
				"msg":  "ok",
				"data": items,
			})
			_, _ = w.Write(resp)
		default:
			t.Fatalf("未预期请求：%s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	service := &Service{}
	result, err := service.RunMiddleAcceleration(MiddleAccelerationRequest{
		RelayURL:     server.URL,
		Username:     "user",
		Password:     "pass",
		EntryID:      "7",
		MiddleDomain: "relay.example.com",
		InputText:    input,
		MaxRetry:     1,
	})
	if err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	if !result.Success {
		t.Fatalf("执行未成功：%s\n日志：%v", result.Message, result.Logs)
	}
	if len(batchCounts) != 2 || batchCounts[0] != 25 || batchCounts[1] != 5 {
		t.Fatalf("分批导入数量不符，期望 [25, 5]，实际：%v", batchCounts)
	}
}

func TestYixunForwardListPagination(t *testing.T) {
	pageRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/forward" {
			pageRequests++
			page := r.URL.Query().Get("page")
			if page == "1" {
				// 第1页返回 1000 条规则，总数 1200
				items := make([]map[string]interface{}, 1000)
				for i := 0; i < 1000; i++ {
					items[i] = map[string]interface{}{
						"id":          i + 1,
						"name":        fmt.Sprintf("rule-%d", i+1),
						"listen_port": 20000 + i,
					}
				}
				resp, _ := json.Marshal(map[string]interface{}{
					"code":  0,
					"msg":   "ok",
					"data":  items,
					"count": 1200,
				})
				_, _ = w.Write(resp)
				return
			} else if page == "2" {
				// 第2页返回剩余 200 条规则
				items := make([]map[string]interface{}, 200)
				for i := 0; i < 200; i++ {
					items[i] = map[string]interface{}{
						"id":          1000 + i + 1,
						"name":        fmt.Sprintf("rule-%d", 1000+i+1),
						"listen_port": 21000 + i,
					}
				}
				resp, _ := json.Marshal(map[string]interface{}{
					"code":  0,
					"msg":   "ok",
					"data":  items,
					"count": 1200,
				})
				_, _ = w.Write(resp)
				return
			}
		}
		t.Fatalf("未预期请求：%s %s", r.Method, r.URL.String())
	}))
	defer server.Close()

	client := &yixunClient{
		baseURL: server.URL,
		client:  server.Client(),
	}
	rules, err := client.forwardList()
	if err != nil {
		t.Fatalf("forwardList 失败：%v", err)
	}
	if len(rules) != 1200 {
		t.Fatalf("规则获取数量不符：期望 1200，实际 %d", len(rules))
	}
	if pageRequests != 2 {
		t.Fatalf("分页请求次数不符：期望 2 次，实际 %d 次", pageRequests)
	}
}

func TestRunMiddleAccelerationHTMLXLSDeliveryTable(t *testing.T) {
	sampleHTML := `<!DOCTYPE html><html><head><meta charset="utf-8"><style>
table { border-collapse: collapse; width: 100%; }
.qr-cell { width: 136px; height: 136px; padding: 4px; background-color: #ffffff; }
.mono { font-family: Consolas, monospace; font-size: 11px; text-align: left; }
</style></head><body>
<table border="1" cellpadding="0" cellspacing="0">
<thead>
<tr>
  <th>国家</th>
  <th>socks5信息</th>
  <th>普通直连节点</th>
  <th>中转加速节点</th>
  <th>普通直连二维码</th>
  <th>中转加速二维码</th>
  <th>初次到期日期</th>
</tr>
</thead>
<tbody>
<tr height="136">
  <td class="country-cell">美国</td>
  <td class="mono highlight">38.181.252.207:8536:eFEf0MRg5ucj:Wzx1z2pM1LrS</td>
  <td class="mono">anytls://be17d419-78c7-4c33-a42c-4be4c2c27bf9@s.tkh11.com:10328?allowInsecure=1&amp;insecure=1&amp;security=tls&amp;sni=bing.com#38.181.252.207</td>
  <td style="color: #94a3b8;">未搭建</td>
  <td class="qr-cell" width="136" height="136" align="center" valign="middle"><img src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==" width="120" height="120" alt="普通直连二维码"/></td>
  <td class="qr-cell" width="136" height="136" align="center" valign="middle" style="color: #94a3b8;">-</td>
  <td class="date-cell">2027-01-10</td>
</tr>
<tr height="136">
  <td class="country-cell">美国</td>
  <td class="mono highlight">38.181.252.63:8536:jLc1Qw19dENm:lp2m9objnh03</td>
  <td class="mono">anytls://6ddc8de1-6554-4d29-a7a5-337e2e70bfc9@s.tkh11.com:10329?allowInsecure=1&amp;insecure=1&amp;security=tls&amp;sni=bing.com#38.181.252.63</td>
  <td style="color: #94a3b8;">未搭建</td>
  <td class="qr-cell" width="136" height="136" align="center" valign="middle"><img src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==" width="120" height="120" alt="普通直连二维码"/></td>
  <td class="qr-cell" width="136" height="136" align="center" valign="middle" style="color: #94a3b8;">-</td>
  <td class="date-cell">2027-01-10</td>
</tr>
</tbody></table></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"token"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/devicegroup":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":[{"id":145,"type":"DeviceGroupType_Inbound","name":"entry"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/forward":
			c1, _ := json.Marshal(map[string]interface{}{"dest": []string{"s.tkh11.com:10328"}})
			c2, _ := json.Marshal(map[string]interface{}{"dest": []string{"s.tkh11.com:10329"}})
			items := []map[string]interface{}{
				{"id": 501, "name": "38.181.252.207", "listen_port": 41328, "status": "ForwardRuleStatus_Normal", "device_group_in": 145, "config": string(c1)},
				{"id": 502, "name": "38.181.252.63", "listen_port": 41329, "status": "ForwardRuleStatus_Normal", "device_group_in": 145, "config": string(c2)},
			}
			resp, _ := json.Marshal(map[string]interface{}{"code": 0, "msg": "ok", "data": items})
			_, _ = w.Write(resp)
		default:
			t.Fatalf("未预期请求：%s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	service := &Service{}
	res, err := service.RunMiddleAccelerationExcelBytes(MiddleAccelerationExcelRequest{
		RelayURL:      server.URL,
		Username:      "8ge",
		Password:      "secret",
		EntryID:       "145",
		MiddleDomain:  "ss.tiktokvideo.io",
		FileName:      "美国节点交付.xls",
		FileBase64:    base64.StdEncoding.EncodeToString([]byte(sampleHTML)),
		MaxRetry:      1,
		ReuseExisting: true,
	}, nil)
	if err != nil {
		t.Fatalf("HTML .xls 中转执行失败：%v", err)
	}
	if !res.Success {
		t.Fatalf("期望全部成功，实际 message=%s", res.Message)
	}
	if res.File.FileName != "中转-美国节点交付.xls" {
		t.Fatalf("导出文件名不符：got %q", res.File.FileName)
	}

	wantLink1 := "anytls://be17d419-78c7-4c33-a42c-4be4c2c27bf9@ss.tiktokvideo.io:41328?allowInsecure=1&insecure=1&security=tls&sni=bing.com#38.181.252.207"
	wantLink2 := "anytls://6ddc8de1-6554-4d29-a7a5-337e2e70bfc9@ss.tiktokvideo.io:41329?allowInsecure=1&insecure=1&security=tls&sni=bing.com#38.181.252.63"
	if !strings.Contains(res.Output, wantLink1) || !strings.Contains(res.Output, wantLink2) {
		t.Fatalf("右侧文本输出未包含中转链接：%s", res.Output)
	}

	rendered := string(res.File.Data)
	if strings.Contains(rendered, "未搭建") {
		t.Fatalf("导出表格中“中转加速节点”仍残留“未搭建”占位符：%s", rendered)
	}
	if !strings.Contains(rendered, "ss.tiktokvideo.io:41328") || !strings.Contains(rendered, "ss.tiktokvideo.io:41329") {
		t.Fatalf("导出表格未写入中转加速节点链接")
	}
	if strings.Count(rendered, `alt="中转加速二维码"`) != 2 {
		t.Fatalf("导出表格未生成 2 个中转加速二维码图片，实际 %d 个", strings.Count(rendered, `alt="中转加速二维码"`))
	}
	if !strings.Contains(rendered, "38.181.252.207:8536:eFEf0MRg5ucj:Wzx1z2pM1LrS") || !strings.Contains(rendered, "2027-01-10") {
		t.Fatalf("导出表格未保留原有 socks5信息 与 初次到期日期 列")
	}
}

func TestBuildMiddleExcelRowsInPlaceColumns(t *testing.T) {
	inputRows := [][]string{
		{"国家", "socks5信息", "普通直连节点", "中转加速节点", "普通直连二维码", "中转加速二维码", "初次到期日期"},
		{"美国", "38.181.252.207:8536:u:p", "anytls://u@s.tkh11.com:10328#1", "未搭建", "扫码", "-", "2027-01-10"},
	}
	linkCol, err := findNodeLinkColumn(inputRows, nil)
	if err != nil || linkCol != 2 {
		t.Fatalf("期望命中第 3 列“普通直连节点”(index=2)，实际 col=%d err=%v", linkCol, err)
	}
	outRows, images := buildMiddleExcelRows(inputRows, linkCol, map[int]string{
		1: "anytls://u@ss.tiktokvideo.io:41328#1",
	})
	if len(outRows[0]) != 7 {
		t.Fatalf("已有“中转加速节点/中转加速二维码”列时应原位回填而不重复插列，实际列数=%d (%v)", len(outRows[0]), outRows[0])
	}
	if outRows[1][3] != "anytls://u@ss.tiktokvideo.io:41328#1" {
		t.Fatalf("中转加速节点未原位回填：%q", outRows[1][3])
	}
	if outRows[1][5] != "扫码" {
		t.Fatalf("中转加速二维码单元格状态未更新：%q", outRows[1][5])
	}
	if len(images) != 2 || images[0].Col != 4 || images[1].Col != 5 {
		t.Fatalf("二维码图片列索引不符：%+v", images)
	}
}

func TestInspectMiddleInputFileAndDirectFilePathRun(t *testing.T) {
	dir := t.TempDir()

	htmlPath := filepath.Join(dir, "交付表格.xls")
	htmlContent := `<!DOCTYPE html><html><body><table>
<thead><tr><th>国家</th><th>socks5信息</th><th>普通直连节点</th><th>中转加速节点</th><th>普通直连二维码</th><th>中转加速二维码</th></tr></thead>
<tbody><tr><td>美国</td><td>38.181.252.207:8536:u:p</td><td>anytls://be17d419-78c7-4c33-a42c-4be4c2c27bf9@s.tkh11.com:10328?security=tls#38.181.252.207</td><td>未搭建</td><td>-</td><td>-</td></tr></tbody>
</table></body></html>`
	if err := os.WriteFile(htmlPath, []byte(htmlContent), 0600); err != nil {
		t.Fatal(err)
	}

	preview, err := InspectMiddleInputFile(htmlPath)
	if err != nil {
		t.Fatalf("InspectMiddleInputFile(.xls) failed: %v", err)
	}
	if !preview.IsTable || preview.LinkCount != 1 || preview.FileName != "交付表格.xls" {
		t.Fatalf("unexpected table preview: %+v", preview)
	}

	txtPath := filepath.Join(dir, "nodes.txt")
	if err := os.WriteFile(txtPath, []byte("1.2.3.4:1080:user:pass\n"), 0600); err != nil {
		t.Fatal(err)
	}
	txtPreview, err := InspectMiddleInputFile(txtPath)
	if err != nil {
		t.Fatalf("InspectMiddleInputFile(.txt) failed: %v", err)
	}
	if txtPreview.IsTable || !strings.Contains(txtPreview.TextContent, "1.2.3.4:1080:user:pass") {
		t.Fatalf("unexpected text preview: %+v", txtPreview)
	}

	biffPath := filepath.Join(dir, "legacy.xls")
	if err := os.WriteFile(biffPath, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectMiddleInputFile(biffPath); err == nil || !strings.Contains(err.Error(), "BIFF") {
		t.Fatalf("expected BIFF .xls rejection, got err=%v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"token"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/devicegroup":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":[{"id":145,"type":"DeviceGroupType_Inbound","name":"entry"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/forward":
			c1, _ := json.Marshal(map[string]interface{}{"dest": []string{"s.tkh11.com:10328"}})
			items := []map[string]interface{}{
				{"id": 601, "name": "38.181.252.207", "listen_port": 41328, "status": "ForwardRuleStatus_Normal", "device_group_in": 145, "config": string(c1)},
			}
			resp, _ := json.Marshal(map[string]interface{}{"code": 0, "msg": "ok", "data": items})
			_, _ = w.Write(resp)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	svc := &Service{}
	res, err := svc.RunMiddleAccelerationExcelBytes(MiddleAccelerationExcelRequest{
		RelayURL:      server.URL,
		Username:      "8ge",
		Password:      "secret",
		EntryID:       "145",
		MiddleDomain:  "ss.tiktokvideo.io",
		FilePath:      htmlPath,
		MaxRetry:      1,
		ReuseExisting: true,
	}, nil)
	if err != nil || !res.Success {
		t.Fatalf("direct FilePath middle excel run failed: res=%+v err=%v", res, err)
	}
	if res.File.FileName != "中转-交付表格.xls" || !strings.Contains(string(res.File.Data), "ss.tiktokvideo.io:41328") {
		t.Fatalf("unexpected FilePath export output: fileName=%q", res.File.FileName)
	}
}


