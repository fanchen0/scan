package scan

import (
	"strings"
	"testing"
)

func TestChromeCDPStartCommandUsesLocalPort(t *testing.T) {
	command, profileDir, err := chromeCDPStartCommand("http://127.0.0.1:9222")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(command, " ")
	for _, want := range []string{
		"open",
		"-na",
		"Google Chrome",
		"--remote-debugging-address=127.0.0.1",
		"--remote-debugging-port=9222",
		"--user-data-dir=",
		"--no-first-run",
		"--no-default-browser-check",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("command missing %q: %s", want, joined)
		}
	}
	if !strings.Contains(profileDir, "scan-chrome-cdp") {
		t.Fatalf("profile dir=%q", profileDir)
	}
}

func TestChromeCDPStartCommandRejectsRemoteHost(t *testing.T) {
	if _, _, err := chromeCDPStartCommand("http://example.com:9222"); err == nil {
		t.Fatal("expected remote cdp host to be rejected")
	}
}
