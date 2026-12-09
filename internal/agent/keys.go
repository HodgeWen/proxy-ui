// Package agent 承载「主控 + 节点」线路两端：节点侧 HTTPS agent 与主控侧 Hub。
package agent

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// KeyPrefix 接入密钥前缀。
const KeyPrefix = "pxn1_"

// 派生上下文：同一接入密钥分别派生 TLS 密钥种子与 Bearer 令牌。
const (
	tlsInfo   = "proxy-ui/agent/tls"
	tokenInfo = "proxy-ui/agent/token"
	hkdfSalt  = "proxy-ui/agent/v1"
)

// Keys 从接入密钥派生出的两样材料。
type Keys struct {
	TLSKey ed25519.PrivateKey // 节点签证书用
	TLSPub ed25519.PublicKey  // 主控钉公钥用
	Token  string             // Bearer
}

// NewKey 生成 pxn1_<base64url(32B)> 接入密钥。
func NewKey() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // 系统随机源不可用属致命错误
	}
	return KeyPrefix + base64.RawURLEncoding.EncodeToString(buf)
}

// Derive 从接入密钥派生 TLS 密钥对与 Bearer 令牌。
func Derive(key string) (Keys, error) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(key), KeyPrefix)
	if !ok || raw == "" {
		return Keys{}, errors.New("接入密钥格式不合法（应以 pxn1_ 开头）")
	}
	secret, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(secret) < 16 {
		return Keys{}, errors.New("接入密钥格式不合法（随机部分需为 base64url）")
	}
	seed, err := hkdf.Key(sha256.New, secret, []byte(hkdfSalt), tlsInfo, ed25519.SeedSize)
	if err != nil {
		return Keys{}, fmt.Errorf("派生 TLS 密钥失败: %w", err)
	}
	token, err := hkdf.Key(sha256.New, secret, []byte(hkdfSalt), tokenInfo, 32)
	if err != nil {
		return Keys{}, fmt.Errorf("派生鉴权令牌失败: %w", err)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return Keys{
		TLSKey: priv,
		TLSPub: priv.Public().(ed25519.PublicKey),
		Token:  base64.RawURLEncoding.EncodeToString(token),
	}, nil
}

// ServerTLS 节点侧 TLS：每次启动用派生私钥现签一张自签证书（主控钉公钥，无需持久化证书）。
func (k Keys) ServerTLS() (*tls.Config, error) {
	if len(k.TLSKey) != ed25519.PrivateKeySize {
		return nil, errors.New("TLS 私钥未初始化")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("生成证书序列号失败: %w", err)
	}
	now := time.Now()
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "proxy-ui-node"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"proxy-ui-node"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, k.TLSPub, k.TLSKey)
	if err != nil {
		return nil, fmt.Errorf("生成节点 TLS 证书失败: %w", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: k.TLSKey}},
	}, nil
}

// ClientTLS 主控侧 TLS：跳过链校验，改为钉死对端证书公钥是否等于派生公钥。
func (k Keys) ClientTLS() *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // 链校验无意义（节点自签）；下面按公钥钉死
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("节点未提供 TLS 证书")
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("解析节点证书失败: %w", err)
			}
			pub, ok := cert.PublicKey.(ed25519.PublicKey)
			if !ok || !pub.Equal(k.TLSPub) {
				return errors.New("节点证书公钥与接入密钥不匹配")
			}
			return nil
		},
	}
}
