package scan

import "testing"

func TestParseDotEnvLine(t *testing.T) {
	tests := []struct {
		name      string
		line      string
		wantKey   string
		wantValue string
		wantOK    bool
	}{
		{name: "plain", line: "STAKE_API_KEY=abc123", wantKey: "STAKE_API_KEY", wantValue: "abc123", wantOK: true},
		{name: "quoted", line: `RAYBET_ORIGIN="https://example.com"`, wantKey: "RAYBET_ORIGIN", wantValue: "https://example.com", wantOK: true},
		{name: "export", line: "export STAKE_POLL_SECONDS=3", wantKey: "STAKE_POLL_SECONDS", wantValue: "3", wantOK: true},
		{name: "comment", line: "# STAKE_API_KEY=abc123", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, value, ok := parseDotEnvLine(tt.line)
			if ok != tt.wantOK {
				t.Fatalf("ok=%v want %v", ok, tt.wantOK)
			}
			if key != tt.wantKey || value != tt.wantValue {
				t.Fatalf("got %q=%q want %q=%q", key, value, tt.wantKey, tt.wantValue)
			}
		})
	}
}
