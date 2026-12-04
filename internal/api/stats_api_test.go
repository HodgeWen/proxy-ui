package api

import (
	"testing"

	"proxy-ui/internal/db"
	"proxy-ui/internal/singbox"
)

// TestUserTrafficRowsAggregateByToken 按订阅用户聚合：累计值来自 TokenTraffic，
// 节点明细来自当前绑定的 UserTraffic，已移除节点的差额单独提示；零流量用户也返回。
func TestUserTrafficRowsAggregateByToken(t *testing.T) {
	a := newInboundTestAPI(t)
	in1, err := a.createInbound(inboundReq{Name: "in-a", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	in2, err := a.createInbound(inboundReq{Name: "in-b", Protocol: singbox.ProtoShadowsocks})
	if err != nil {
		t.Fatal(err)
	}
	token, err := a.createToken(tokenReq{Name: new("alice"), NodeInbounds: &[]uint{in1.ID, in2.ID}})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := a.createToken(tokenReq{Name: new("zero")})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&db.TokenTraffic{TokenID: token.ID, UploadBytes: 100, DownloadBytes: 50}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&db.UserTraffic{
		Tag: token.Nodes[0].Name, TokenID: token.ID, UploadBytes: 80, DownloadBytes: 30,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&db.UserTraffic{
		Tag: token.Nodes[1].Name, TokenID: token.ID, UploadBytes: 10, DownloadBytes: 10,
	}).Error; err != nil {
		t.Fatal(err)
	}

	rows, err := a.trafficRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应按订阅用户返回 2 行, got %+v", rows)
	}
	got := rows[0]
	if got.Name != "alice" || got.UploadBytes != 100 || got.DownloadBytes != 50 || got.TotalBytes != 150 {
		t.Errorf("用户累计值不符: %+v", got)
	}
	if got.NodeCount != 2 || len(got.Nodes) != 2 {
		t.Errorf("当前节点明细应为 2 个: %+v", got.Nodes)
	}
	if got.RemovedBytes != 20 {
		t.Errorf("已移除节点历史流量 = 150 - 130 = 20, got %d", got.RemovedBytes)
	}
	if got.Nodes[0].InboundName != "in-a" || got.Nodes[0].Protocol != singbox.ProtoVLESS {
		t.Errorf("节点 1 明细不符: %+v", got.Nodes[0])
	}
	if rows[1].Name != empty.Name || rows[1].NodeCount != 0 || rows[1].TotalBytes != 0 {
		t.Errorf("零流量用户也应返回空行: %+v", rows[1])
	}
}

// TestRemoveTokenNodeDropsDisplayTrafficKeepsQuota 取消勾选入站删除节点展示流量，
// 但配额累计保留；重新勾选生成的同名节点不会继承旧展示用量。
func TestRemoveTokenNodeDropsDisplayTrafficKeepsQuota(t *testing.T) {
	a := newInboundTestAPI(t)
	in1, err := a.createInbound(inboundReq{Name: "keep-in", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	in2, err := a.createInbound(inboundReq{Name: "drop-in", Protocol: singbox.ProtoVLESS})
	if err != nil {
		t.Fatal(err)
	}
	token, err := a.createToken(tokenReq{Name: new("bob"), NodeInbounds: &[]uint{in1.ID, in2.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&db.TokenTraffic{TokenID: token.ID, UploadBytes: 70, DownloadBytes: 30}).Error; err != nil {
		t.Fatal(err)
	}
	for _, node := range token.Nodes {
		if err := a.db.Create(&db.UserTraffic{
			Tag: node.Name, TokenID: token.ID, UploadBytes: 10, DownloadBytes: 5,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var droppedName string
	for _, node := range token.Nodes {
		if node.InboundID == in2.ID {
			droppedName = node.Name
		}
	}

	if _, err := a.updateToken(token.ID, tokenReq{NodeInbounds: &[]uint{in1.ID}}); err != nil {
		t.Fatalf("取消勾选入站失败: %v", err)
	}
	var display int64
	a.db.Model(&db.UserTraffic{}).Where("tag = ?", droppedName).Count(&display)
	if display != 0 {
		t.Errorf("取消勾选后节点展示流量应删除, got %d", display)
	}
	var quota db.TokenTraffic
	if err := a.db.First(&quota, "token_id = ?", token.ID).Error; err != nil {
		t.Fatal(err)
	}
	if quota.UploadBytes != 70 || quota.DownloadBytes != 30 {
		t.Errorf("取消勾选不应清零配额累计: %+v", quota)
	}

	// 重新勾选：同名节点重建，但不会继承已删除的展示流量
	view, err := a.updateToken(token.ID, tokenReq{NodeInbounds: &[]uint{in1.ID, in2.ID}})
	if err != nil {
		t.Fatalf("重新勾选入站失败: %v", err)
	}
	for _, node := range view.Nodes {
		if node.InboundID != in2.ID {
			continue
		}
		a.db.Model(&db.UserTraffic{}).Where("tag = ?", node.Name).Count(&display)
		if display != 0 {
			t.Errorf("重建同名节点不应继承旧展示流量, got %d", display)
		}
		return
	}
	t.Fatal("重新勾选后未找到该入站节点")
}
