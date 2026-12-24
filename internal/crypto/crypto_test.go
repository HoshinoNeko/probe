package crypto

import (
	"testing"
)

func TestPasswordAndBoxAndHMAC(t *testing.T) {
	hash, err := HashPassword("s3cr3t-pass!")
	if err != nil {
		t.Fatalf("hash password failed: %v", err)
	}
	if !VerifyPassword("s3cr3t-pass!", hash) {
		t.Fatal("expected password to verify")
	}
	if VerifyPassword("wrong", hash) {
		t.Fatal("expected wrong password to fail")
	}

	box, err := NewBox("master-key-123")
	if err != nil {
		t.Fatalf("new box failed: %v", err)
	}
	enc, err := box.Encrypt("hello-secret")
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	dec, err := box.Decrypt(enc)
	if err != nil || dec != "hello-secret" {
		t.Fatalf("decrypt mismatch: %q err=%v", dec, err)
	}

	sig := ComputeAgentHMAC("node-secret", "uuid-1", "nonce-abc", 1700000000)
	if !VerifyAgentHMAC("node-secret", "uuid-1", "nonce-abc", 1700000000, sig) {
		t.Fatal("expected agent hmac to verify")
	}
	if VerifyAgentHMAC("node-secret", "uuid-1", "nonce-abc", 1700000001, sig) {
		t.Fatal("expected tampered timestamp to fail hmac")
	}

	dir := t.TempDir()
	certPath, keyPath, fp1, err := EnsureSelfSignedCert(dir)
	if err != nil || certPath == "" || keyPath == "" || len(fp1) != 64 {
		t.Fatalf("ensure cert failed: %v fp=%s", err, fp1)
	}
	_, _, fp2, err := EnsureSelfSignedCert(dir)
	if err != nil || fp1 != fp2 {
		t.Fatalf("expected idempotent cert fingerprint, got %s vs %s", fp1, fp2)
	}
}
