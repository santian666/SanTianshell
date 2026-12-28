package core

import (
	"strings"
	"testing"
)

func TestSearchNodeConnectionsSQLPushdownAndEncryptedFallback(t *testing.T) {
	svc := NewServiceWithDataDir(t.TempDir())
	t.Cleanup(func() { _ = svc.Close() })

	input := strings.Join([]string{
		"149.102.33.10:1080:user_alpha:PassSecret991\t2027-01-10\tDE_batch%1\tDE",
		"149.102.33.20:2080:user_beta:OnlyInCipher777\t2027-02-15\tJP_residential\tJP",
		"86.53.65.102:8873:user_gamma:GammaKey888\t2027-03-20\tUK_isp\tGB",
	}, "\n")
	imp, err := svc.ImportNodeConnections(input)
	if err != nil {
		t.Fatalf("ImportNodeConnections: %v", err)
	}
	if imp.Imported != 3 {
		t.Fatalf("Imported = %d, want 3 (msg=%s)", imp.Imported, imp.Message)
	}

	// 1) 明文字段 SQL 下推检索（含 % / _ 特殊字符转义）
	byRemark, err := svc.SearchNodeConnections("de_batch%1", 10)
	if err != nil {
		t.Fatalf("SearchNodeConnections remark: %v", err)
	}
	if len(byRemark) != 1 || byRemark[0].IP != "149.102.33.10" {
		t.Fatalf("unexpected remark result: %+v", byRemark)
	}

	byPort, err := svc.SearchNodeConnections("8873", 10)
	if err != nil {
		t.Fatalf("SearchNodeConnections port: %v", err)
	}
	if len(byPort) != 1 || byPort[0].IP != "86.53.65.102" {
		t.Fatalf("unexpected port result: %+v", byPort)
	}

	// 2) 加密字段（password / connection_str）兜底检索与解密还原
	byEncryptedPass, err := svc.SearchNodeConnections("OnlyInCipher777", 10)
	if err != nil {
		t.Fatalf("SearchNodeConnections encrypted fallback: %v", err)
	}
	if len(byEncryptedPass) != 1 || byEncryptedPass[0].IP != "149.102.33.20" || byEncryptedPass[0].Password != "OnlyInCipher777" {
		t.Fatalf("unexpected encrypted fallback result: %+v", byEncryptedPass)
	}
}

func TestDeletedRecordsAndSBConfigLayeredCacheInvalidation(t *testing.T) {
	svc := NewServiceWithDataDir(t.TempDir())
	t.Cleanup(func() { _ = svc.Close() })

	if err := svc.SaveVPS(VPS{ID: "vps-1", Alias: "vps-1", Address: "198.51.100.10", Port: 22, Username: "root"}); err != nil {
		t.Fatalf("SaveVPS: %v", err)
	}

	cfgA := generateConfig("node-a", "vless-reality", 20101, "", "socks", map[string]any{
		"server": "149.102.33.88", "server_port": 1080, "username": "u1", "password": "p1",
	}, false, true, "bing.com")
	cfgB := generateConfig("node-b", "vless-reality", 20102, "", "socks", map[string]any{
		"server": "149.102.33.89", "server_port": 1080, "username": "u2", "password": "p2",
	}, false, true, "bing.com")

	if err := svc.saveNodeConfigMap("vps-1", map[string]map[string]any{
		"node-a.json": cfgA,
		"node-b.json": cfgB,
	}); err != nil {
		t.Fatalf("saveNodeConfigMap: %v", err)
	}

	loaded1, err := svc.loadNodeConfigMap("vps-1")
	if err != nil || len(loaded1) != 2 {
		t.Fatalf("loadNodeConfigMap #1: len=%d err=%v", len(loaded1), err)
	}
	// 第二次应命中 sbConfigRawByAlias 内存签名缓存
	loaded2, err := svc.loadNodeConfigMap("vps-1")
	if err != nil || len(loaded2) != 2 {
		t.Fatalf("loadNodeConfigMap #2: len=%d err=%v", len(loaded2), err)
	}

	// 转入删除记录并校验 deleted_records 缓存命中与写失效
	moved, err := svc.moveNodesToDeletedRecords("vps-1", []string{"node-a.json"})
	if err != nil || moved != 1 {
		t.Fatalf("moveNodesToDeletedRecords: moved=%d err=%v", moved, err)
	}
	afterMove, err := svc.loadNodeConfigMap("vps-1")
	if err != nil || len(afterMove) != 1 {
		t.Fatalf("loadNodeConfigMap after move: len=%d err=%v", len(afterMove), err)
	}

	recs1, err := svc.GetDeletedRecords()
	if err != nil || len(recs1) != 1 {
		t.Fatalf("GetDeletedRecords #1: len=%d err=%v", len(recs1), err)
	}
	recs2, err := svc.GetDeletedRecords()
	if err != nil || len(recs2) != 1 || recs2[0].NodeTag != "node-a" {
		t.Fatalf("GetDeletedRecords #2 (cached): %+v err=%v", recs2, err)
	}

	// 恢复后缓存应立即失效
	res, err := svc.RestoreDeletedRecord(recs2[0].ID)
	if err != nil || !res.Success {
		t.Fatalf("RestoreDeletedRecord: %+v err=%v", res, err)
	}
	recsAfterRestore, err := svc.GetDeletedRecords()
	if err != nil || len(recsAfterRestore) != 0 {
		t.Fatalf("GetDeletedRecords after restore: len=%d err=%v", len(recsAfterRestore), err)
	}
}
