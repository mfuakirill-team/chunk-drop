package direct

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
)

// advertiseScript is the long-running PowerShell script: starts the
// WinRT WiFiDirectAdvertisementPublisher in autonomous group-owner +
// legacy mode, reports STARTED, then heartbeats STATUS lines. Line
// protocol: STARTED / STATUS <state> / WARN <msg> / FAILED <msg>.
//
// PowerShell 5.1 cannot resolve WinRT types by bare name: each type
// literal must carry its namespace + ContentType=WindowsRuntime. The
// OUI/value properties are IBuffer, not byte arrays (the official
// WinRT sample uses CryptographicBuffer / DataWriter).
const advertiseScript = `param([string]$Marker = "ChunkDrop-00000000")
$ErrorActionPreference = 'Stop'
function Say($msg) { [Console]::Out.WriteLine($msg); [Console]::Out.Flush() }
try {
  $pub = [Windows.Devices.WiFiDirect.WiFiDirectAdvertisementPublisher, Windows.Devices.WiFiDirect, ContentType=WindowsRuntime]::new()
  $pub.Advertisement.IsAutonomousGroupOwnerEnabled = $true
  $pub.Advertisement.ListenStateDiscoverability = [Windows.Devices.WiFiDirect.WiFiDirectAdvertisementListenStateDiscoverability, Windows.Devices.WiFiDirect, ContentType=WindowsRuntime]::Normal
  # Legacy mode: connectable by wpa_supplicant-style peers AND runs
  # the built-in DHCP server on the group.
  $pub.Advertisement.LegacySettings.IsEnabled = $true
  $pub.Advertisement.LegacySettings.Ssid = $Marker
  try {
    $ie = [Windows.Devices.WiFiDirect.WiFiDirectInformationElement, Windows.Devices.WiFiDirect, ContentType=WindowsRuntime]::new()
    $ie.Oui = [Windows.Security.Cryptography.CryptographicBuffer, Windows.Security.Cryptography, ContentType=WindowsRuntime]::CreateFromByteArray([byte[]]@(0x50, 0x6F, 0x9A))
    $ie.OuiType = 0x11
    $ie.Value = [Windows.Security.Cryptography.CryptographicBuffer, Windows.Security.Cryptography, ContentType=WindowsRuntime]::ConvertStringToBinary($Marker, [Windows.Security.Cryptography.BinaryStringEncoding, Windows.Security.Cryptography, ContentType=WindowsRuntime]::Utf8)
    $pub.Advertisement.InformationElements.Add($ie)
  } catch {
    Say "WARN vendor IE rejected: $($_.Exception.Message) (SSID still carries the marker)"
  }
  $pub.Start()
  $status = "$($pub.Status)"
  if ($status -ne 'Started') { throw "publisher did not start: $status" }
  Say "STARTED"
  while ($true) {
    Start-Sleep -Seconds 10
    $status = "$($pub.Status)"
    Say "STATUS $status"
    if ($status -ne 'Started') { exit 1 }
  }
} catch {
  Say "FAILED $($_.Exception.Message)"
  exit 1
}
`

// probeScript checks the two gates for Direct link on Windows — WinRT
// Wi-Fi Direct projection present (Windows 10+) and a visible 802.11
// adapter — with distinct exit codes:
//
//	0 = ok, 2 = WinRT types unavailable, 3 = no Wi-Fi adapter,
//	4 = Get-NetAdapter unavailable, 1 = other failure.
const probeScript = `$ErrorActionPreference = 'Stop'
try {
  $null = [Windows.Devices.WiFiDirect.WiFiDirectAdvertisementPublisher, Windows.Devices.WiFiDirect, ContentType=WindowsRuntime]
} catch {
  [Console]::Error.WriteLine("WinRT Wi-Fi Direct unavailable: $($_.Exception.Message)")
  exit 2
}
try {
  $null = Get-Command Get-NetAdapter -ErrorAction Stop
} catch {
  [Console]::Error.WriteLine("Get-NetAdapter unavailable")
  exit 4
}
try {
  $a = @(Get-NetAdapter -ErrorAction Stop | Where-Object { $_.MediaType -like '*802.11*' })
} catch {
  [Console]::Error.WriteLine("adapter query failed: $($_.Exception.Message)")
  exit 1
}
if ($a.Count -eq 0) { exit 3 }
exit 0
`

// encodePowerShellCommand encodes a script for powershell
// -EncodedCommand (base64 of UTF-16LE) — avoids Windows command-line
// quoting/newline pitfalls entirely.
func encodePowerShellCommand(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// winLineKind parses one line of the advertise script protocol.
type winLine struct {
	kind  string // "started", "status", "warn", "failed", "unknown"
	value string
}

func parseWinLine(line string) winLine {
	line = strings.TrimSpace(line)
	switch {
	case line == "STARTED":
		return winLine{kind: "started"}
	case strings.HasPrefix(line, "STATUS "):
		return winLine{kind: "status", value: strings.TrimSpace(strings.TrimPrefix(line, "STATUS "))}
	case strings.HasPrefix(line, "WARN "):
		return winLine{kind: "warn", value: strings.TrimSpace(strings.TrimPrefix(line, "WARN "))}
	case strings.HasPrefix(line, "FAILED "), line == "FAILED":
		return winLine{kind: "failed", value: strings.TrimSpace(strings.TrimPrefix(line, "FAILED"))}
	default:
		return winLine{kind: "unknown", value: line}
	}
}

// winAdvertisingDetail builds the "searching" detail for a running
// publisher, keeping any vendor-IE warning visible instead of letting
// the later STARTED line overwrite it.
func winAdvertisingDetail(warn string) string {
	const base = "advertising — waiting for another engine to join (this Windows build only advertises)"
	warn = strings.TrimSpace(warn)
	if warn == "" {
		return base
	}
	return base + " — " + warn
}

// winStatusFatal reports whether a STATUS heartbeat means the
// publisher is no longer advertising (anything other than "Started").
func winStatusFatal(status string) bool {
	status = strings.TrimSpace(status)
	return status != "" && status != "Started"
}

// probeFailureDetail maps a probe exit code (or timeout) to a human
// reason for the dashboard detail line. Empty string means success.
func probeFailureDetail(code int, timedOut bool, stderr string) string {
	if code == 0 && !timedOut {
		return ""
	}
	if timedOut {
		return "Windows PowerShell probe timed out (WinRT Wi-Fi Direct check)"
	}
	tail := stderrTailFrom(stderr)
	switch code {
	case 2:
		if tail != "" {
			return "WinRT Wi-Fi Direct types unavailable (Windows 10+ required): " + tail
		}
		return "WinRT Wi-Fi Direct types unavailable — Windows 10+ required"
	case 3:
		return "no 802.11 Wi-Fi adapter visible to Windows"
	case 4:
		return "Get-NetAdapter unavailable — cannot check for a Wi-Fi adapter"
	default:
		if tail != "" {
			return "WinRT Wi-Fi Direct probe failed: " + tail
		}
		return "WinRT Wi-Fi Direct probe failed"
	}
}

// stderrTailFrom trims a captured stderr stream to its last 300
// characters for compact dashboard errors.
func stderrTailFrom(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return s
}

// groupAdapterName matches the naming pattern of Windows' Wi-Fi
// Direct virtual adapters ("Local Area Connection* 12", the WinRT
// API surface also calls them "Wi-Fi Direct … Virtual Adapter").
func groupAdapterName(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "local area connection*") || strings.Contains(n, "wi-fi direct")
}
