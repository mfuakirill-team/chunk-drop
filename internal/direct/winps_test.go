package direct

import (
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf16"
)

func decodePowerShellCommand(t *testing.T, enc string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("encoded script has odd byte length %d", len(raw))
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

func TestEncodePowerShellCommandRoundTrip(t *testing.T) {
	script := "$ErrorActionPreference = 'Stop'\r\nWrite-Output 'héllo'\n"
	got := decodePowerShellCommand(t, encodePowerShellCommand(script))
	if got != script {
		t.Fatalf("round trip = %q, want %q", got, script)
	}
}

// The embedded WinRT script must use the real API surface (explicit
// WinRT type loads, autonomous GO + legacy settings, IBuffer OUI/value,
// Publisher.Status) — guards against regressing to the broken draft
// (LegacySettingsEnabled / State / New-Object without WinRT load).
func TestAdvertiseScriptAPI(t *testing.T) {
	required := []string{
		"ContentType=WindowsRuntime",
		"IsAutonomousGroupOwnerEnabled = $true",
		"ListenStateDiscoverability",
		"LegacySettings.IsEnabled = $true",
		"LegacySettings.Ssid = $Marker",
		"CryptographicBuffer",
		"CreateFromByteArray",
		"ConvertStringToBinary",
		"InformationElements.Add($ie)",
		`$status = "$($pub.Status)"`,
		`if ($status -ne 'Started')`,
	}
	for _, tok := range required {
		if !strings.Contains(advertiseScript, tok) {
			t.Errorf("advertiseScript missing %q", tok)
		}
	}
	forbidden := []string{
		"LegacySettingsEnabled",
		".State",
		"InformationElements.Append",
		"New-Object Windows.Devices",
	}
	for _, tok := range forbidden {
		if strings.Contains(advertiseScript, tok) {
			t.Errorf("advertiseScript still contains broken token %q", tok)
		}
	}
	probeRequired := []string{
		"ContentType=WindowsRuntime",
		"Get-NetAdapter",
		"MediaType -like '*802.11*'",
		"exit 2",
		"exit 3",
		"exit 4",
	}
	for _, tok := range probeRequired {
		if !strings.Contains(probeScript, tok) {
			t.Errorf("probeScript missing %q", tok)
		}
	}
}

func TestParseWinLine(t *testing.T) {
	cases := []struct {
		in         string
		kind, want string
	}{
		{"STARTED", "started", ""},
		{"STARTED\r", "started", ""},
		{"STATUS Started", "status", "Started"},
		{"STATUS Stopped", "status", "Stopped"},
		{"STATUS Aborted", "status", "Aborted"},
		{"WARN vendor IE rejected: nope", "warn", "vendor IE rejected: nope"},
		{"FAILED publisher did not start: Aborted", "failed", "publisher did not start: Aborted"},
		{"FAILED", "failed", ""},
		{"random noise", "unknown", "random noise"},
	}
	for _, tc := range cases {
		got := parseWinLine(tc.in)
		if got.kind != tc.kind || got.value != tc.want {
			t.Errorf("parseWinLine(%q) = %+v, want kind=%q value=%q", tc.in, got, tc.kind, tc.want)
		}
	}
}

func TestWinAdvertisingDetailKeepsWarning(t *testing.T) {
	base := winAdvertisingDetail("")
	if !strings.Contains(base, "only advertises") || strings.Contains(base, "vendor IE") {
		t.Fatalf("base detail = %q", base)
	}
	withWarn := winAdvertisingDetail("vendor IE rejected: nope")
	if !strings.Contains(withWarn, "only advertises") || !strings.Contains(withWarn, "vendor IE rejected: nope") {
		t.Fatalf("warning dropped: %q", withWarn)
	}
}

func TestWinStatusFatal(t *testing.T) {
	if winStatusFatal("Started") || winStatusFatal("") || winStatusFatal("  ") {
		t.Error("Started/empty status must not be fatal")
	}
	for _, st := range []string{"Stopped", "Aborted", "Created", "Unknown"} {
		if !winStatusFatal(st) {
			t.Errorf("status %q must be fatal", st)
		}
	}
}

func TestProbeFailureDetail(t *testing.T) {
	if d := probeFailureDetail(0, false, ""); d != "" {
		t.Errorf("success detail = %q, want empty", d)
	}
	if d := probeFailureDetail(0, true, ""); !strings.Contains(d, "timed out") {
		t.Errorf("timeout detail = %q", d)
	}
	if d := probeFailureDetail(2, false, "WinRT: no type"); !strings.Contains(d, "WinRT Wi-Fi Direct") || !strings.Contains(d, "no type") {
		t.Errorf("code 2 detail = %q", d)
	}
	if d := probeFailureDetail(3, false, ""); !strings.Contains(d, "802.11") {
		t.Errorf("code 3 detail = %q", d)
	}
	if d := probeFailureDetail(4, false, ""); !strings.Contains(d, "Get-NetAdapter") {
		t.Errorf("code 4 detail = %q", d)
	}
	if d := probeFailureDetail(1, false, "boom"); !strings.Contains(d, "boom") {
		t.Errorf("code 1 detail = %q", d)
	}
}

func TestStderrTailFrom(t *testing.T) {
	if got := stderrTailFrom("  \r\n "); got != "" {
		t.Errorf("blank tail = %q", got)
	}
	long := strings.Repeat("a", 400) + "TAIL"
	got := stderrTailFrom(long)
	if len(got) != 300 || !strings.HasSuffix(got, "TAIL") {
		t.Errorf("long tail len=%d suffix ok? %q", len(got), got[len(got)-10:])
	}
}

func TestGroupAdapterName(t *testing.T) {
	yes := []string{
		"Local Area Connection* 12",
		"local area connection* 1",
		"Microsoft Wi-Fi Direct Virtual Adapter",
		"Wi-Fi Direct Virtual Adapter #2",
	}
	for _, n := range yes {
		if !groupAdapterName(n) {
			t.Errorf("%q should match a Wi-Fi Direct group adapter", n)
		}
	}
	no := []string{"Wi-Fi", "Ethernet", "Local Area Connection", "vEthernet (WSL)"}
	for _, n := range no {
		if groupAdapterName(n) {
			t.Errorf("%q should not match a Wi-Fi Direct group adapter", n)
		}
	}
}
