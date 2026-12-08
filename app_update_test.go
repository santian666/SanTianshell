package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		v1   string
		v2   string
		want int
	}{
		{"0.1.35", "0.1.34", 1},
		{"v0.1.35", "0.1.35", 0},
		{"0.1.34", "v0.1.35", -1},
		{"0.2.0", "0.1.99", 1},
		{"1.0.0-rc1", "0.9.9", 1},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.v1, tc.v2); got != tc.want {
			t.Fatalf("compareSemver(%q, %q) = %d, want %d", tc.v1, tc.v2, got, tc.want)
		}
	}
}

func TestAppUpdateCheckAndValidateZip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "SanTianShell-windows-amd64-v9.9.9.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("SanTianShell.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("MZ-dummy"))
	_ = zw.Close()
	_ = f.Close()

	if !isValidUpdateZip(zipPath, 0) {
		t.Fatalf("expected valid update zip containing SanTianShell.exe")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.URL.Path, "/repos/santian666/SanTianShell/releases/latest") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(githubLatestRelease{
			TagName:     "v9.9.9",
			Body:        "纯净版发布与软件更新支持",
			PublishedAt: "2026-11-24T12:00:00Z",
			Assets: []githubReleaseAsset{
				{Name: "SanTianShell-Setup-9.9.9.exe", Size: 100, BrowserDownloadURL: "https://example.com/setup.exe"},
				{Name: "SanTianShell-windows-amd64-9.9.9.zip", Size: 200, BrowserDownloadURL: "https://example.com/app.zip"},
			},
		})
	}))
	defer srv.Close()

	mgr := newAppUpdateManager()
	mgr.apiBaseURL = srv.URL
	info, err := mgr.CheckUpdate()
	if err != nil {
		t.Fatalf("CheckUpdate failed: %v", err)
	}
	if !info.Available || info.Status != "update_available" {
		t.Fatalf("expected update_available, got %+v", info)
	}
	if info.AssetName != "SanTianShell-windows-amd64-9.9.9.zip" {
		t.Fatalf("expected zip asset selected, got %q", info.AssetName)
	}
}

func TestAppUpdateAndInfoRespectLockState(t *testing.T) {
	a := &App{unlocked: false}
	if _, err := a.CheckAppUpdate(); err == nil {
		t.Fatalf("expected CheckAppUpdate to fail while locked")
	}
	if err := a.ApplyAppUpdate(); err == nil {
		t.Fatalf("expected ApplyAppUpdate to fail while locked")
	}
	if _, err := a.DeleteHosts(nil); err == nil || err.Error() != "软件已锁定，请先输入密保" {
		t.Fatalf("expected DeleteHosts(nil) to fail with lock error, got %v", err)
	}
	lockedInfo := a.GetAppInfo()
	if lockedInfo.DataDir != "" || lockedInfo.LogDir != "" {
		t.Fatalf("expected DataDir/LogDir hidden while locked, got %+v", lockedInfo)
	}
	a.unlocked = true
	unlockedInfo := a.GetAppInfo()
	if unlockedInfo.DataDir == "" || unlockedInfo.LogDir == "" {
		t.Fatalf("expected DataDir/LogDir visible while unlocked, got %+v", unlockedInfo)
	}
}

func TestDownloadUpdateAssetStops416Recursion(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "update.zip")
	if err := os.WriteFile(dest, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := downloadUpdateAsset(srv.URL, dest, 1024, nil)
	if err == nil {
		t.Fatalf("expected error on repeated 416 response")
	}
	if hits != 2 {
		t.Fatalf("expected exactly 2 attempts (initial + 1 retry), got %d", hits)
	}
}

func TestExtractZipArchiveRejectsExcessFileCount(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "many.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for i := 0; i <= appUpdateMaxZipFiles; i++ {
		w, err := zw.Create(filepath.Join("dir", "f_"+string(rune('a'+(i%26)))+"_"+filepath.Base(t.Name())+string(rune('0'+(i%10)))+string(rune('0'+((i/10)%10)))+string(rune('0'+((i/100)%10)))+string(rune('0'+((i/1000)%10)))))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
	}
	_ = zw.Close()
	_ = f.Close()

	if err := extractZipArchive(zipPath, filepath.Join(dir, "out")); err == nil {
		t.Fatalf("expected extractZipArchive to reject archive with >%d files", appUpdateMaxZipFiles)
	}
}

func TestHasUpdateRestartArg(t *testing.T) {
	if hasUpdateRestartArg(nil) || hasUpdateRestartArg([]string{"--foo"}) {
		t.Fatalf("expected false when restart arg absent")
	}
	if !hasUpdateRestartArg([]string{"--foo", updateRestartArg}) {
		t.Fatalf("expected true when %q present", updateRestartArg)
	}
}

func TestCheckUpdateFallsBackToWebRedirectWhenAPIFails(t *testing.T) {
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 模拟 api.github.com 发生代理连接中断或 403 限流
		w.WriteHeader(http.StatusForbidden)
	}))
	defer apiSrv.Close()

	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.EqualFold(r.URL.Path, "/santian666/SanTianshell/releases/latest"):
			http.Redirect(w, r, "/santian666/SanTianshell/releases/tag/v9.9.9", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer webSrv.Close()

	mgr := newAppUpdateManager()
	mgr.apiBaseURL = apiSrv.URL
	mgr.webBaseURL = webSrv.URL

	info, err := mgr.CheckUpdate()
	if err != nil {
		t.Fatalf("expected web 302 fallback to succeed when API fails, got error: %v", err)
	}
	if !info.Available || info.LatestVersion != "v9.9.9" {
		t.Fatalf("unexpected fallback update info: %+v", info)
	}
	wantAsset := "SanTianShell-9.9.9-Windows-x64.zip"
	if info.AssetName != wantAsset || !strings.HasSuffix(info.DownloadURL, "/releases/download/v9.9.9/"+wantAsset) {
		t.Fatalf("unexpected fallback asset/url: name=%q url=%q", info.AssetName, info.DownloadURL)
	}
}

func TestSanitizeUpdateErrorStripsLongSignedQuery(t *testing.T) {
	uerr := &url.Error{
		Op:  "Get",
		URL: "https://release-assets.githubusercontent.com/github-production-release-asset/111/222/SanTianShell.zip?sp=r&jwt=eyJ0eXAiOiJKV1QiLCJhbGciOiJSUzI1NiJ9",
		Err: errors.New("connection reset by peer"),
	}
	got := sanitizeUpdateError(uerr).Error()
	if strings.Contains(got, "jwt=") || strings.Contains(got, "sp=r") {
		t.Fatalf("expected signed query parameters stripped, got: %s", got)
	}
	if !strings.Contains(got, "release-assets.githubusercontent.com") {
		t.Fatalf("expected host retained in sanitized error, got: %s", got)
	}
}
