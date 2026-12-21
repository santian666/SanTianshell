//go:build windows

package filedialog

import (
	"path/filepath"
	"runtime"
	"testing"
	"unicode/utf16"
	"unsafe"
)

func TestOpenFileNameWStructSize(t *testing.T) {
	if runtime.GOARCH == "amd64" {
		if got := unsafe.Sizeof(openFileNameW{}); got != 152 {
			t.Fatalf("expected sizeof(OPENFILENAMEW)=152 on windows/amd64, got %d", got)
		}
	}
}

func TestRunHelperIfRequestedIgnoresNormalArgs(t *testing.T) {
	if RunHelperIfRequested([]string{"--santianshell-updated"}) {
		t.Fatal("RunHelperIfRequested should return false for non-helper args")
	}
}

func TestNormalizeFiltersAndOFNBuffer(t *testing.T) {
	normalized := normalizeFilters([]FileFilter{
		{DisplayName: "SSH 私钥", Pattern: "id_*;*.pem;*"},
		{DisplayName: "", Pattern: "*"},
	})
	if len(normalized) != 2 {
		t.Fatalf("unexpected filter count: %d", len(normalized))
	}
	if normalized[0].Pattern != "id_*;*.pem;*.*" {
		t.Fatalf("expected bare * normalized to *.*, got %q", normalized[0].Pattern)
	}
	if normalized[1].Pattern != "*.*" || normalized[1].DisplayName != "*.*" {
		t.Fatalf("unexpected second filter: %+v", normalized[1])
	}

	buf := buildOFNFilterUTF16(normalized)
	if len(buf) < 4 || buf[len(buf)-1] != 0 || buf[len(buf)-2] != 0 {
		t.Fatalf("OFN filter buffer must be double-null terminated: %v", buf)
	}
}

func TestParseOFNMultiSelectBuffer(t *testing.T) {
	single := append(utf16.Encode([]rune(`C:\Temp\a.json`)), 0, 0)
	gotSingle := parseOFNMultiSelectBuffer(single)
	if len(gotSingle) != 1 || gotSingle[0] != `C:\Temp\a.json` {
		t.Fatalf("single file parse mismatch: %v", gotSingle)
	}

	var multi []uint16
	for _, part := range []string{`C:\Temp`, "a.json", "b.json"} {
		multi = append(multi, utf16.Encode([]rune(part))...)
		multi = append(multi, 0)
	}
	multi = append(multi, 0)
	gotMulti := parseOFNMultiSelectBuffer(multi)
	if len(gotMulti) != 2 ||
		gotMulti[0] != filepath.Join(`C:\Temp`, "a.json") ||
		gotMulti[1] != filepath.Join(`C:\Temp`, "b.json") {
		t.Fatalf("multi file parse mismatch: %v", gotMulti)
	}
}
