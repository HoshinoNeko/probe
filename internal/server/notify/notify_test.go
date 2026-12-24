package notify

import (
	"net"
	"testing"
)

func TestSSRFIPBlocking(t *testing.T) {
	blocked := []string{"127.0.0.1", "::1", "169.254.169.254", "10.0.0.1", "172.16.0.5", "192.168.1.1", "0.0.0.0"}
	for _, s := range blocked {
		if !isBlockedSSRFIP(net.ParseIP(s), false) {
			t.Errorf("expected %s to be blocked when allowPrivate=false", s)
		}
	}
	// Loopback and cloud IMDS remain blocked even when allowPrivate=true
	for _, s := range []string{"127.0.0.1", "::1", "169.254.169.254"} {
		if !isBlockedSSRFIP(net.ParseIP(s), true) {
			t.Errorf("expected %s to remain blocked even when allowPrivate=true", s)
		}
	}
	// Public IPs are allowed
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if isBlockedSSRFIP(net.ParseIP(s), false) {
			t.Errorf("expected public IP %s to be allowed", s)
		}
	}
}

func TestValidateOutboundURL(t *testing.T) {
	if err := ValidateOutboundURL("https://hooks.slack.com/services/a/b/c"); err != nil {
		t.Errorf("valid https url rejected: %v", err)
	}
	for _, bad := range []string{"", "file:///etc/passwd", "gopher://127.0.0.1:6379", "ftp://example.com"} {
		if err := ValidateOutboundURL(bad); err == nil {
			t.Errorf("expected bad url %q to fail validation", bad)
		}
	}
}
