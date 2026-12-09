package subscription

import (
	"encoding/json"
	"testing"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// TestMultiServerNodeHosts 本机与远程节点各自取所属服务器的 host / ipv6，并按服务器分别派生 -ipv6 节点。
func TestMultiServerNodeHosts(t *testing.T) {
	s, database := newTestService(t)
	if err := database.Create(&db.Setting{Key: db.SettingServerHost, Value: "local.example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&db.Setting{Key: db.SettingServerIPv6, Value: "2001:db8::1"}).Error; err != nil {
		t.Fatal(err)
	}
	server := db.Server{Name: "hk", Host: "hk.example.com", AgentPort: 2096, IPv6: "2001:db8::2", Secret: "pxn1_test"}
	if err := database.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	localIn := db.Inbound{Name: "local-vless", Protocol: singbox.ProtoVLESS, Listen: "::", ListenPort: 10001, Enabled: true, Config: "{}"}
	remoteIn := db.Inbound{ServerID: server.ID, Name: "remote-vless", Protocol: singbox.ProtoVLESS, Listen: "::", ListenPort: 10002, Enabled: true, Config: "{}"}
	if err := database.Create(&localIn).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&remoteIn).Error; err != nil {
		t.Fatal(err)
	}
	token := db.SubscriptionToken{Token: "multi", Name: "u"}
	if err := database.Create(&token).Error; err != nil {
		t.Fatal(err)
	}
	for _, in := range []db.Inbound{localIn, remoteIn} {
		cred, err := singbox.NewCredential(singbox.ProtoVLESS)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(cred)
		user := db.InboundUser{InboundID: in.ID, Name: "multi-" + in.Name, Credential: string(raw), Enabled: true}
		if err := database.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&db.SubscriptionNode{TokenID: token.ID, InboundID: in.ID, InboundUserID: user.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}

	data, err := s.Fetch(token.Token, "panel.example.com:8080")
	if err != nil {
		t.Fatalf("组装订阅失败: %v", err)
	}
	got := make(map[string]Node, len(data.Nodes))
	for _, node := range data.Nodes {
		got[node.Tag] = node
	}
	cases := map[string]string{
		"local-vless":       "local.example.com",
		"local-vless-ipv6":  "2001:db8::1",
		"remote-vless":      "hk.example.com",
		"remote-vless-ipv6": "2001:db8::2",
	}
	for tag, want := range cases {
		node, ok := got[tag]
		if !ok {
			t.Errorf("缺少节点 %s: %+v", tag, data.Nodes)
			continue
		}
		if node.Server != want {
			t.Errorf("节点 %s server = %q, want %q", tag, node.Server, want)
		}
	}
}
