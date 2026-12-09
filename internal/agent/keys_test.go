package agent

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNewKeyAndDerive 同一密钥两端派生结果一致；坏密钥被拒。
func TestNewKeyAndDerive(t *testing.T) {
	key := NewKey()
	if !strings.HasPrefix(key, KeyPrefix) {
		t.Fatalf("密钥前缀不符: %s", key)
	}
	a, err := Derive(key)
	if err != nil {
		t.Fatalf("派生失败: %v", err)
	}
	b, err := Derive(key)
	if err != nil {
		t.Fatalf("重复派生失败: %v", err)
	}
	if a.Token != b.Token || !a.TLSPub.Equal(b.TLSPub) {
		t.Error("同一密钥两次派生结果不一致")
	}
	if len(a.TLSKey) != ed25519.PrivateKeySize || a.Token == "" {
		t.Errorf("派生材料不完整: %+v", a)
	}
	for _, bad := range []string{"", "pxn1_", "abc", "pxn1_%%%", "pxn2_abc"} {
		if _, err := Derive(bad); err == nil {
			t.Errorf("非法密钥 %q 应报错", bad)
		}
	}
}

// TestTLSHandshakePinsDerivedKey 正确密钥可完成 HTTPS 握手，错误密钥因公钥不匹配被拒。
func TestTLSHandshakePinsDerivedKey(t *testing.T) {
	keys, err := Derive(NewKey())
	if err != nil {
		t.Fatal(err)
	}
	serverTLS, err := keys.ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	srv.TLS = serverTLS
	srv.StartTLS()
	defer srv.Close()

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: keys.ClientTLS()}}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("正确密钥握手失败: %v", err)
	}
	resp.Body.Close()

	other, err := Derive(NewKey())
	if err != nil {
		t.Fatal(err)
	}
	badClient := &http.Client{Transport: &http.Transport{TLSClientConfig: other.ClientTLS()}}
	if _, err := badClient.Get(srv.URL); err == nil {
		t.Fatal("错误密钥不应通过证书公钥校验")
	}
}
