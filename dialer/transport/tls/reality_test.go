package tls

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	utls "github.com/metacubex/utls"
)

func TestParseFingerprint(t *testing.T) {
	if got := ParseFingerprint("chrome"); got != utls.HelloChrome_131 {
		t.Fatalf("chrome fingerprint = %v, want HelloChrome_131", got)
	}
	if got := ParseFingerprint("firefox"); got != utls.HelloFirefox_Auto {
		t.Fatalf("firefox fingerprint = %v, want HelloFirefox_Auto", got)
	}
	if got := ParseFingerprint("random"); got != utls.HelloRandomized {
		t.Fatalf("random fingerprint = %v, want HelloRandomized", got)
	}
}

func TestDecodeRealityParams(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	pub, err := decodeRealityPublicKey(pubB64)
	if err != nil {
		t.Fatalf("decodeRealityPublicKey failed: %v", err)
	}
	if string(pub.Bytes()) != string(priv.PublicKey().Bytes()) {
		t.Fatalf("decoded public key mismatch")
	}

	if _, err := decodeRealityPublicKey("invalid"); err == nil {
		t.Fatalf("expected error for invalid public key")
	}

	sid, err := decodeRealityShortID("01020304")
	if err != nil {
		t.Fatalf("decodeRealityShortID failed: %v", err)
	}
	if sid != [8]byte{0x01, 0x02, 0x03, 0x04} {
		t.Fatalf("unexpected short id: %v", sid)
	}
	if _, err := decodeRealityShortID("zzzz"); err == nil {
		t.Fatalf("expected error for invalid short id")
	}
}

func TestDialUTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "https://")
	raw, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := DialUTLS(raw, "example.com", []string{"http/1.1"}, true, "chrome")
	if err != nil {
		t.Fatalf("DialUTLS failed: %v", err)
	}
	defer conn.Close()

	_, _ = conn.Write([]byte("GET / HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n"))
	body, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if !strings.Contains(string(body), "ok") {
		t.Fatalf("unexpected HTTP response: %q", string(body))
	}
}
