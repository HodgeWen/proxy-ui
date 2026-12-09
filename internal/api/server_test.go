package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"proxy-ui/internal/agent"
	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// mustServer 新建一台远程服务器记录。
func mustServer(t *testing.T, a *API, name string) db.Server {
	t.Helper()
	server := db.Server{Name: name, Host: "node.example.com", AgentPort: 2096, Secret: agent.NewKey()}
	if err := a.db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	return server
}

// seedInboundUser 为入站写入一个启用用户（让入站进入内核配置）。
func seedInboundUser(t *testing.T, a *API, inboundID uint) {
	t.Helper()
	cred, err := singbox.NewCredential(singbox.ProtoVLESS)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cred)
	if err := a.db.Create(&db.InboundUser{
		InboundID: inboundID, Name: fmt.Sprintf("user-%d", inboundID), Credential: string(raw), Enabled: true,
	}).Error; err != nil {
		t.Fatal(err)
	}
}

// inboundTags 提取配置里的入站 tag。
func inboundTags(cfg singbox.Config) []string {
	tags := make([]string, 0, len(cfg.Inbounds))
	for _, raw := range cfg.Inbounds {
		if m, ok := raw.(map[string]any); ok {
			if tag, ok := m["tag"].(string); ok {
				tags = append(tags, tag)
			}
		}
	}
	return tags
}

// TestBuildKernelConfigPerServer 入站按 server_id 过滤，出站/规则/DNS 全局共用。
func TestBuildKernelConfigPerServer(t *testing.T) {
	a := newInboundTestAPI(t)
	server := mustServer(t, a, "hk-1")

	local, err := a.createInbound(inboundReq{Name: "local-in", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	remoteID := server.ID
	remote, err := a.createInbound(inboundReq{Name: "remote-in", Protocol: singbox.ProtoVLESS, ServerID: &remoteID})
	if err != nil {
		t.Fatal(err)
	}
	seedInboundUser(t, a, local.ID)
	seedInboundUser(t, a, remote.ID)

	localCfg, err := a.buildKernelConfig(0)
	if err != nil {
		t.Fatal(err)
	}
	if tags := inboundTags(localCfg); len(tags) != 1 || tags[0] != "local-in" {
		t.Errorf("本机配置应只含本机入站: %v", tags)
	}
	remoteCfg, err := a.buildKernelConfig(server.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tags := inboundTags(remoteCfg); len(tags) != 1 || tags[0] != "remote-in" {
		t.Errorf("远程配置应只含该服务器入站: %v", tags)
	}
}

// TestInboundPortUniquePerServer 端口同服务器内唯一，跨服务器允许相同端口。
func TestInboundPortUniquePerServer(t *testing.T) {
	a := newInboundTestAPI(t)
	serverA := mustServer(t, a, "a")
	serverB := mustServer(t, a, "b")

	if _, err := a.createInbound(inboundReq{Name: "local", Protocol: singbox.ProtoVLESS, ListenPort: 23456}); err != nil {
		t.Fatalf("本机入站创建失败: %v", err)
	}
	idA := serverA.ID
	if _, err := a.createInbound(inboundReq{Name: "a-in", Protocol: singbox.ProtoVLESS, ServerID: &idA, ListenPort: 23456}); err != nil {
		t.Fatalf("跨服务器同端口应允许: %v", err)
	}
	idB := serverB.ID
	if _, err := a.createInbound(inboundReq{Name: "b-in", Protocol: singbox.ProtoVLESS, ServerID: &idB, ListenPort: 23456}); err != nil {
		t.Fatalf("跨服务器同端口应允许: %v", err)
	}
	if _, err := a.createInbound(inboundReq{Name: "a-dup", Protocol: singbox.ProtoVLESS, ServerID: &idA, ListenPort: 23456}); err == nil {
		t.Fatal("同服务器重复端口应被拒绝")
	}
}

// TestRemoteInboundRejectsPathCert 远程入站不能引用 path 模式（主控本机路径）证书。
func TestRemoteInboundRejectsPathCert(t *testing.T) {
	a := newInboundTestAPI(t)
	server := mustServer(t, a, "hk")
	cert := db.Certificate{Name: "local-path", Mode: singbox.CertModePath, CertPath: "/etc/ssl/c.pem", KeyPath: "/etc/ssl/k.pem"}
	if err := a.db.Create(&cert).Error; err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(map[string]any{
		"tls": map[string]any{"enabled": true, "certMode": singbox.CertModeManaged, "certId": cert.ID},
	})
	id := server.ID
	_, err := a.createInbound(inboundReq{
		Name: "bad-remote", Protocol: singbox.ProtoTrojan, ServerID: &id, Config: config,
	})
	if err == nil || !strings.Contains(err.Error(), "路径引用") {
		t.Fatalf("远程入站引用 path 证书应被拒绝: %v", err)
	}
}

// TestDeleteServerWithInboundRejected 仍有入站的服务器不能删除。
func TestDeleteServerWithInboundRejected(t *testing.T) {
	a := newInboundTestAPI(t)
	server := mustServer(t, a, "hk")
	id := server.ID
	if _, err := a.createInbound(inboundReq{Name: "keep-in", Protocol: singbox.ProtoVLESS, ServerID: &id}); err != nil {
		t.Fatal(err)
	}
	if err := a.deleteServer(server.ID); err == nil {
		t.Fatal("仍有入站的服务器应拒绝删除")
	}
	if err := a.db.Where("server_id = ?", server.ID).Delete(&db.Inbound{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.deleteServer(server.ID); err != nil {
		t.Fatalf("入站删除后应可删除服务器: %v", err)
	}
}
