package ws

import (
	"net/http"
	"testing"
)

func TestCheckOriginBlocksSubstringBypass(t *testing.T) {
	h := NewHub(nil, nil)
	cases := []struct {
		name   string
		host   string
		origin string
		want   bool
	}{
		{"same origin https", "probe.example.com", "https://probe.example.com", true},
		{"same origin with port", "localhost:8080", "http://localhost:8080", true},
		{"no origin header", "probe.example.com", "", true},
		{"subdomain suffix spoof", "probe.example.com", "https://probe.example.com.evil.com", false},
		{"prefix spoof", "probe.example.com", "https://evil-probe.example.com", false},
		{"query spoof", "probe.example.com", "https://evil.com/?probe.example.com", false},
		{"javascript scheme", "probe.example.com", "javascript://probe.example.com", false},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(http.MethodGet, "https://"+tc.host+"/ws", nil)
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if got := h.upgrader.CheckOrigin(req); got != tc.want {
			t.Errorf("%s: CheckOrigin(%q on host %q) = %v, want %v", tc.name, tc.origin, tc.host, got, tc.want)
		}
	}
}
