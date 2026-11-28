package tls

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	stdtls "crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	utls "github.com/metacubex/utls"
	"golang.org/x/crypto/hkdf"
)

// ParseFingerprint maps a Clash/v2ray client-fingerprint string to a uTLS ClientHelloID.
func ParseFingerprint(fp string) utls.ClientHelloID {
	switch strings.ToLower(strings.TrimSpace(fp)) {
	case "chrome", "":
		return utls.HelloChrome_131
	case "firefox":
		return utls.HelloFirefox_Auto
	case "safari":
		return utls.HelloSafari_Auto
	case "ios":
		return utls.HelloIOS_Auto
	case "android":
		return utls.HelloAndroid_11_OkHttp
	case "edge":
		return utls.HelloEdge_Auto
	case "360":
		return utls.Hello360_Auto
	case "qq":
		return utls.HelloQQ_Auto
	case "random", "randomized":
		return utls.HelloRandomized
	default:
		return utls.HelloChrome_Auto
	}
}

// DialUTLS performs a TLS handshake over rawConn, using uTLS when fingerprint is non-empty.
func DialUTLS(rawConn net.Conn, serverName string, alpn []string, skipVerify bool, fingerprint string) (net.Conn, error) {
	if strings.TrimSpace(fingerprint) == "" {
		tlsConn := stdtls.Client(rawConn, &stdtls.Config{
			ServerName:         serverName,
			NextProtos:         alpn,
			InsecureSkipVerify: skipVerify,
		})
		if err := tlsConn.Handshake(); err != nil {
			_ = rawConn.Close()
			return nil, err
		}
		return tlsConn, nil
	}

	uConn := utls.UClient(rawConn, &utls.Config{
		ServerName:         serverName,
		NextProtos:         alpn,
		InsecureSkipVerify: skipVerify,
	}, ParseFingerprint(fingerprint))
	if err := uConn.Handshake(); err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	return uConn, nil
}

func decodeRealityPublicKey(s string) (*ecdh.PublicKey, error) {
	s = strings.TrimSpace(s)
	var b []byte
	var err error
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	} {
		if b, err = enc.DecodeString(s); err == nil && len(b) == 32 {
			break
		}
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("invalid reality public key")
	}
	return ecdh.X25519().NewPublicKey(b)
}

func decodeRealityShortID(s string) ([8]byte, error) {
	var sid [8]byte
	s = strings.TrimSpace(s)
	if s == "" {
		return sid, nil
	}
	b, err := hex.DecodeString(s)
	if err != nil || len(b) > 8 {
		return sid, fmt.Errorf("invalid reality short-id: %q", s)
	}
	copy(sid[:], b)
	return sid, nil
}

// DialReality performs a VLESS REALITY client handshake over rawConn using uTLS.
func DialReality(rawConn net.Conn, serverName, publicKey, shortID, fingerprint string) (net.Conn, error) {
	peerPub, err := decodeRealityPublicKey(publicKey)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	sid, err := decodeRealityShortID(shortID)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}

	var authKey []byte
	uCfg := &utls.Config{
		ServerName:         serverName,
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("reality: missing server certificate")
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return err
			}
			if pub, ok := cert.PublicKey.(ed25519.PublicKey); ok {
				h := hmac.New(sha512.New, authKey)
				h.Write(pub)
				if hmac.Equal(h.Sum(nil), cert.Signature) {
					return nil
				}
			}
			return fmt.Errorf("reality: server certificate verification failed")
		},
	}

	uConn := utls.UClient(rawConn, uCfg, ParseFingerprint(fingerprint))
	if err := uConn.BuildHandshakeState(); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: build handshake state: %w", err)
	}

	ks := uConn.HandshakeState.State13.KeyShareKeys
	privKey := ks.Ecdhe
	if privKey == nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: missing X25519 key share in uTLS fingerprint")
	}

	sharedSecret, err := privKey.ECDH(peerPub)
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: ECDH failed: %w", err)
	}

	hello := uConn.HandshakeState.Hello
	authKey = make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, sharedSecret, hello.Random[:20], []byte("REALITY")), authKey); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: HKDF failed: %w", err)
	}

	block, err := aes.NewCipher(authKey)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}

	var plainText [16]byte
	plainText[0] = 1
	plainText[1] = 8
	plainText[2] = 2
	plainText[3] = 0
	binary.BigEndian.PutUint32(plainText[4:8], uint32(time.Now().Unix()))
	copy(plainText[8:16], sid[:])

	hello.SessionId = make([]byte, 32)
	if err := uConn.MarshalClientHello(); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: marshal client hello: %w", err)
	}
	aead.Seal(hello.SessionId[:0], hello.Random[20:], plainText[:], hello.Raw)
	if err := uConn.MarshalClientHello(); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: re-marshal client hello: %w", err)
	}

	if err := uConn.Handshake(); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("reality: handshake: %w", err)
	}
	return uConn, nil
}
