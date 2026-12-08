package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePortLimitSpeed(t *testing.T) {
	tests := []struct {
		raw         string
		defaultUnit string
		want        uint64
		wantErr     bool
	}{
		{raw: "0", defaultUnit: "Mbps", want: 0},
		{raw: "不限速", defaultUnit: "Mbps", want: 0},
		{raw: "30", defaultUnit: "Mbps", want: 3_750_000},
		{raw: "30", defaultUnit: "MB/s", want: 30_000_000},
		{raw: "20Mbps", defaultUnit: "MB/s", want: 2_500_000},
		{raw: "3.75MB/s", defaultUnit: "Mbps", want: 3_750_000},
		{raw: "500KB/s", defaultUnit: "Mbps", want: 500_000},
		{raw: "1Gbps", defaultUnit: "Mbps", want: 125_000_000},
		{raw: "1KB/s", defaultUnit: "Mbps", wantErr: true},
		{raw: "", defaultUnit: "Mbps", wantErr: true},
		{raw: "abc", defaultUnit: "Mbps", wantErr: true},
	}
	for _, tt := range tests {
		got, err := ParsePortLimitSpeed(tt.raw, tt.defaultUnit)
		if tt.wantErr {
			if err == nil {
				t.Errorf("ParsePortLimitSpeed(%q, %q) expected error, got %d", tt.raw, tt.defaultUnit, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParsePortLimitSpeed(%q, %q) unexpected error: %v", tt.raw, tt.defaultUnit, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParsePortLimitSpeed(%q, %q) = %d, want %d", tt.raw, tt.defaultUnit, got, tt.want)
		}
	}
}

func TestBuildPortLimitWireRequestValidation(t *testing.T) {
	wire, err := buildPortLimitWireRequest(PortLimitActionRequest{
		Action:      "set_port",
		Port:        20001,
		RateText:    "50",
		DefaultUnit: "Mbps",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if wire.Action != "set_port" || wire.Port != 20001 || wire.RateBps != 6_250_000 {
		t.Fatalf("unexpected wire request: %+v", wire)
	}

	if _, err := buildPortLimitWireRequest(PortLimitActionRequest{Action: "rm -rf /"}); err == nil {
		t.Fatal("expected unknown action to be rejected")
	}
	if _, err := buildPortLimitWireRequest(PortLimitActionRequest{Action: "set_port", Port: 0, RateText: "10"}); err == nil {
		t.Fatal("expected zero port to be rejected")
	}
	if _, err := buildPortLimitWireRequest(PortLimitActionRequest{Action: "set_unit", Unit: "Kbps"}); err == nil {
		t.Fatal("expected invalid unit to be rejected")
	}
	if _, err := buildPortLimitWireRequest(PortLimitActionRequest{Action: "set_direction", Direction: "invalid"}); err == nil {
		t.Fatal("expected invalid direction to be rejected")
	}
	if _, err := buildPortLimitWireRequest(PortLimitActionRequest{Action: "set_mode", Mode: "invalid"}); err == nil {
		t.Fatal("expected invalid mode to be rejected")
	}

	// Reversed range should auto-normalize when within allowed span.
	rangeWire, err := buildPortLimitWireRequest(PortLimitActionRequest{
		Action:      "set_range",
		PortStart:   20100,
		PortEnd:     20001,
		RateText:    "20Mbps",
		DefaultUnit: "Mbps",
	})
	if err != nil {
		t.Fatalf("unexpected set_range error: %v", err)
	}
	if rangeWire.PortStart != 20001 || rangeWire.PortEnd != 20100 {
		t.Fatalf("expected reversed range normalized to 20001-20100, got %d-%d", rangeWire.PortStart, rangeWire.PortEnd)
	}

	// Oversized custom override range must be rejected to prevent config/UI bloat.
	if _, err := buildPortLimitWireRequest(PortLimitActionRequest{
		Action:    "set_range",
		PortStart: 10000,
		PortEnd:   60000,
		RateText:  "30Mbps",
	}); err == nil || !strings.Contains(err.Error(), "2000") {
		t.Fatalf("expected oversized set_range to be rejected, got: %v", err)
	}

	// apply_global defaults to 10000-60000 and converts M rate properly.
	globalWire, err := buildPortLimitWireRequest(PortLimitActionRequest{
		Action:      "apply_global",
		RateText:    "50",
		DefaultUnit: "Mbps",
		Unit:        "Mbps",
	})
	if err != nil {
		t.Fatalf("unexpected apply_global error: %v", err)
	}
	if globalWire.PortStart != 10000 || globalWire.PortEnd != 60000 || globalWire.RateBps != 6_250_000 {
		t.Fatalf("unexpected apply_global wire: %+v", globalWire)
	}
}

func TestParsePortLimitProbeOutputStates(t *testing.T) {
	notInstalled := parsePortLimitProbeOutput("vps-1", "__PL_META__installed=0;active=0;sock=0\n")
	if notInstalled.State != "not_installed" || notInstalled.Installed {
		t.Fatalf("expected not_installed, got %+v", notInstalled)
	}

	stopped := parsePortLimitProbeOutput("vps-1", "__PL_META__installed=1;active=0;sock=0\n")
	if stopped.State != "stopped" || !stopped.Installed || stopped.ServiceActive {
		t.Fatalf("expected stopped, got %+v", stopped)
	}

	statusJSON := `{"ok":true,"status":{"version":"1.0.2","uptime_seconds":120,"config":{"enabled":true,"port_min":10000,"port_max":60000,"default_rate_bps":3750000,"display_unit":"Mbps","direction":"both","mode":"range","port_overrides":{"20001":6250000},"whitelist_ports":[443]},"engine":{"backend":"ebpf-clsact","edt_supported":true,"ecn_supported":true,"attachments":[]},"active_limited_count":50001,"listening_in_range":3,"total_tx_rate_bps":1250000,"total_rx_rate_bps":250000,"ssh_protected_ports":[22],"ports":[],"mem_alloc_bytes":4194304,"goroutines":12}}`
	running := parsePortLimitProbeOutput("vps-1", "__PL_META__installed=1;active=1;sock=1\n__PL_JSON__"+statusJSON+"\n")
	if running.State != "running" || !running.Installed || !running.ServiceActive || running.Status == nil {
		t.Fatalf("expected running with status, got %+v", running)
	}
	if running.Status.Version != "1.0.2" || running.Status.Config.PortMin != 10000 || running.Status.ActiveLimitedCnt != 50001 {
		t.Fatalf("parsed status fields mismatch: %+v", running.Status)
	}
}

func TestBuildPortLimitIPCCommandAndExtractJSON(t *testing.T) {
	raw, _ := json.Marshal(portLimitIPCWireRequest{Action: "status"})
	cmd := buildPortLimitIPCCommand(raw)
	if !strings.Contains(cmd, portLimitSocketPath) || !strings.Contains(cmd, "python3") || !strings.Contains(cmd, "socat") {
		t.Fatalf("IPC command missing expected transport fallbacks: %s", cmd)
	}
	got := extractLastJSONLine("sudo warning line\n{\"ok\":true,\"message\":\"done\"}\n")
	if got != `{"ok":true,"message":"done"}` {
		t.Fatalf("extractLastJSONLine = %q", got)
	}
}

func TestBuildPortLimitDeployCommandPreservesConfigAndSyncsFQSysctl(t *testing.T) {
	cmd := buildPortLimitDeployCommand()
	if !strings.Contains(cmd, "if [ ! -f /etc/portlimit/config.json ]; then") {
		t.Fatalf("deploy command must preserve existing /etc/portlimit/config.json on upgrade/reinstall: %s", cmd)
	}
	if !strings.Contains(cmd, "sysctl -w net.core.default_qdisc=fq") {
		t.Fatalf("deploy command should ensure default_qdisc=fq when BBR is active: %s", cmd)
	}
	if !strings.Contains(cmd, portLimitInstallURL) {
		t.Fatalf("deploy command missing install URL: %s", cmd)
	}
}
