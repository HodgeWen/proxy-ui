package db

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	fixtureAdminName    = "admin"
	fixturePasswordHash = "$2a$10$fixturefixturefixturefixturefixturefixturefixturefixture"
	fixtureToken        = "v2-token-123"
	fixtureServerHost   = "panel.example.com"
	fixtureServerIPv6   = "2001:db8::10"
)

// legacyInboundV2 v2 的入站表：无 server_id，listen_port 全局唯一。
type legacyInboundV2 struct {
	ID         uint   `gorm:"primaryKey"`
	Name       string `gorm:"uniqueIndex;size:64"`
	Protocol   string `gorm:"size:32;index"`
	Listen     string `gorm:"size:64"`
	ListenPort int    `gorm:"uniqueIndex"`
	Enabled    bool   `gorm:"default:true"`
	Config     string `gorm:"type:text"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (legacyInboundV2) TableName() string { return "inbounds" }

// TestOpenMigratesV2 v2 库升级到 v3：数据全保留、旧入站归本机、索引替换、迁移前备份可读。
func TestOpenMigratesV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	createV2Fixture(t, path)

	g, err := Open(path)
	if err != nil {
		t.Fatalf("迁移 v2 库失败: %v", err)
	}

	if got := schemaVersionOf(t, g); got != schemaVersion {
		t.Errorf("结构版本 = %d, want %d", got, schemaVersion)
	}

	// 管理员未重置
	var adminCount int64
	if err := g.Model(&Admin{}).Count(&adminCount).Error; err != nil {
		t.Fatal(err)
	}
	if adminCount != 1 {
		t.Fatalf("管理员数量 = %d, want 1", adminCount)
	}
	var admin Admin
	if err := g.First(&admin).Error; err != nil {
		t.Fatal(err)
	}
	if admin.Username != fixtureAdminName || admin.PasswordHash != fixturePasswordHash {
		t.Errorf("管理员被改动: username=%q hash=%q", admin.Username, admin.PasswordHash)
	}

	// 设置保留
	if got := settingValue(t, g, SettingServerHost); got != fixtureServerHost {
		t.Errorf("server_host = %q, want %q", got, fixtureServerHost)
	}
	if got := settingValue(t, g, SettingServerIPv6); got != fixtureServerIPv6 {
		t.Errorf("server_ipv6 = %q, want %q", got, fixtureServerIPv6)
	}

	// 入站数量不变，全部归本机
	var inbounds []Inbound
	if err := g.Order("id").Find(&inbounds).Error; err != nil {
		t.Fatal(err)
	}
	if len(inbounds) != 2 {
		t.Fatalf("入站数量 = %d, want 2", len(inbounds))
	}
	ports := map[string]int{}
	for _, in := range inbounds {
		if in.ServerID != 0 {
			t.Errorf("入站 %s 的 server_id = %d, want 0", in.Name, in.ServerID)
		}
		ports[in.Name] = in.ListenPort
	}
	if ports["vless-in"] != 10001 || ports["hy2-in"] != 10002 {
		t.Errorf("入站端口被改动: %v", ports)
	}
	if n := sqliteObjectCount(t, g, "table", "servers"); n != 1 {
		t.Error("迁移后应创建 servers 表")
	}
	if !hasColumn(t, g, "inbounds", "server_id") {
		t.Error("迁移后 inbounds 应包含 server_id 列")
	}

	// 订阅用户与绑定
	var token SubscriptionToken
	if err := g.Where("token = ?", fixtureToken).First(&token).Error; err != nil {
		t.Fatalf("订阅用户丢失: %v", err)
	}
	if token.Name != "alice" || token.TrafficLimitBytes != 1<<30 {
		t.Errorf("订阅用户字段被改动: %+v", token)
	}
	var bindCount int64
	if err := g.Model(&SubscriptionNode{}).Where("token_id = ?", token.ID).Count(&bindCount).Error; err != nil {
		t.Fatal(err)
	}
	if bindCount != 1 {
		t.Errorf("订阅绑定数量 = %d, want 1", bindCount)
	}

	// 证书（managed 与 path 各一条）
	var certs []Certificate
	if err := g.Order("id").Find(&certs).Error; err != nil {
		t.Fatal(err)
	}
	if len(certs) != 2 || certs[0].Mode != "managed" || certs[1].Mode != "path" {
		t.Errorf("证书数据不符: %+v", certs)
	}

	// AI 供应商与模型
	var provider AIProvider
	if err := g.Where("name = ?", "openai").First(&provider).Error; err != nil {
		t.Fatalf("AI 供应商丢失: %v", err)
	}
	if provider.APIKey != "sk-test" {
		t.Errorf("AI Key 被改动: %q", provider.APIKey)
	}
	var model AIModel
	if err := g.Where("model_id = ?", "gpt-test").First(&model).Error; err != nil {
		t.Fatalf("AI 模型丢失: %v", err)
	}

	// 出站 / 规则 / 规则集 / 策略组
	assertCount(t, g, &Outbound{}, 1, "出站")
	assertCount(t, g, &Rule{}, 1, "规则")
	assertCount(t, g, &RuleSet{}, 1, "规则集")
	assertCount(t, g, &RuleSetItem{}, 1, "规则集内容项")
	assertCount(t, g, &PolicyGroup{}, 1, "策略组")

	// 流量数据
	var userTraffic UserTraffic
	if err := g.Where("tag = ?", "alice").First(&userTraffic).Error; err != nil {
		t.Fatalf("用户流量丢失: %v", err)
	}
	if userTraffic.UploadBytes != 100 || userTraffic.DownloadBytes != 200 {
		t.Errorf("用户流量被改动: %+v", userTraffic)
	}
	var tokenTraffic TokenTraffic
	if err := g.Where("token_id = ?", token.ID).First(&tokenTraffic).Error; err != nil {
		t.Fatalf("配额流量丢失: %v", err)
	}
	if tokenTraffic.UploadBytes != 300 || tokenTraffic.DownloadBytes != 400 {
		t.Errorf("配额流量被改动: %+v", tokenTraffic)
	}
	assertCount(t, g, &TrafficBucket{}, 1, "流量桶")
	assertCount(t, g, &InboundEventBucket{}, 1, "入站事件桶")

	// 索引替换：旧全局端口索引消失，新复合索引存在
	if n := sqliteObjectCount(t, g, "index", "idx_inbounds_listen_port"); n != 0 {
		t.Error("旧索引 idx_inbounds_listen_port 应已删除")
	}
	if n := sqliteObjectCount(t, g, "index", "idx_inbound_server_port"); n != 1 {
		t.Error("新索引 idx_inbound_server_port 应存在")
	}

	// 迁移前备份：可打开、仍是 v2 结构、旧数据完整
	backup := fmt.Sprintf("%s.bak-%d", path, schemaVersion-1)
	bak := openRaw(t, backup)
	if got := schemaVersionOf(t, bak); got != schemaVersion-1 {
		t.Errorf("备份结构版本 = %d, want %d", got, schemaVersion-1)
	}
	if n := sqliteObjectCount(t, bak, "table", "inbounds"); n != 1 {
		t.Fatalf("备份文件应包含 inbounds 表, got %d", n)
	}
	var bakAdmin Admin
	if err := bak.First(&bakAdmin).Error; err != nil {
		t.Fatalf("备份中管理员丢失: %v", err)
	}
	if bakAdmin.Username != fixtureAdminName || bakAdmin.PasswordHash != fixturePasswordHash {
		t.Error("备份中管理员被改动")
	}
	var bakInbounds int64
	if err := bak.Model(&legacyInboundV2{}).Count(&bakInbounds).Error; err != nil {
		t.Fatalf("备份中入站读取失败: %v", err)
	}
	if bakInbounds != 2 {
		t.Errorf("备份中入站数量 = %d, want 2", bakInbounds)
	}
	if hasColumn(t, bak, "inbounds", "server_id") {
		t.Error("备份应是迁移前的 v2 结构（不含 server_id）")
	}
	closeRaw(t, bak)
	closeRaw(t, g)

	// 再次启动：不重复迁移、不重复备份、数据不变
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	defer closeRaw(t, reopened)
	assertCount(t, reopened, &Inbound{}, 2, "重开后入站")
	backups, err := filepath.Glob(path + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Errorf("同版本重开不应再备份, 备份文件 = %v", backups)
	}
}

// TestOpenCreatesFreshSchema 全新空库自动建表并标记当前版本。
func TestOpenCreatesFreshSchema(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatalf("打开空库失败: %v", err)
	}
	defer closeRaw(t, g)
	if got := schemaVersionOf(t, g); got != schemaVersion {
		t.Errorf("结构版本 = %d, want %d", got, schemaVersion)
	}
	if n := sqliteObjectCount(t, g, "table", "servers"); n != 1 {
		t.Error("空库初始化应创建 servers 表")
	}
	if n := sqliteObjectCount(t, g, "index", "idx_inbound_server_port"); n != 1 {
		t.Error("空库初始化应创建复合端口索引")
	}
	assertCount(t, g, &Inbound{}, 0, "空库入站")
}

// TestOpenKeepsExistingData 当前版本库再次打开时不动数据，也不生成备份。
func TestOpenKeepsExistingData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keep.db")
	g, err := Open(path)
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	if err := g.Create(&Inbound{Name: "keep-in", Protocol: "vless", Listen: "::", ListenPort: 12345}).Error; err != nil {
		t.Fatalf("写入入站失败: %v", err)
	}
	closeRaw(t, g)

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	defer closeRaw(t, reopened)
	assertCount(t, reopened, &Inbound{}, 1, "重开后入站")
	backups, err := filepath.Glob(path + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 0 {
		t.Errorf("当前版本重开不应备份, got %v", backups)
	}
}

// TestOpenSkipsAutoMigrateOnCurrentVersion 版本相符时只使用现有结构，不再自动建表。
func TestOpenSkipsAutoMigrateOnCurrentVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-automigrate.db")
	g, err := Open(path)
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	if err := g.Exec("DROP TABLE servers").Error; err != nil {
		t.Fatal(err)
	}
	closeRaw(t, g)

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	defer closeRaw(t, reopened)
	if n := sqliteObjectCount(t, reopened, "table", "servers"); n != 0 {
		t.Error("当前版本不应由 AutoMigrate 重建缺失的表（结构变化必须走版本迁移）")
	}
}

// TestOpenCurrentSchemaIndexes 当前结构使用「同服务器内端口唯一」复合索引，不含旧的全局端口索引。
func TestOpenCurrentSchemaIndexes(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "indexes.db"))
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	defer closeRaw(t, g)
	if n := sqliteObjectCount(t, g, "index", "idx_inbounds_listen_port"); n != 0 {
		t.Error("不应存在旧的全局端口索引")
	}
	if n := sqliteObjectCount(t, g, "index", "idx_inbound_server_port"); n != 1 {
		t.Fatal("缺少同服务器端口复合索引")
	}
	// 不同服务器可以使用同一端口
	if err := g.Create(&Inbound{Name: "local", Protocol: "vless", Listen: "::", ListenPort: 23456}).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Create(&Inbound{ServerID: 1, Name: "remote", Protocol: "vless", Listen: "::", ListenPort: 23456}).Error; err != nil {
		t.Fatalf("不同服务器同端口应允许: %v", err)
	}
	if err := g.Create(&Inbound{ServerID: 1, Name: "dup", Protocol: "vless", Listen: "::", ListenPort: 23456}).Error; err == nil {
		t.Error("同服务器重复端口应被唯一索引拒绝")
	}
}

// TestOpenRejectsNewerSchema 库版本高于面板时拒绝启动，不修改数据库。
func TestOpenRejectsNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newer.db")
	g, err := Open(path)
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	if err := g.Create(&Inbound{Name: "keep", Protocol: "vless", Listen: "::", ListenPort: 12345}).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Exec("PRAGMA user_version = 4").Error; err != nil {
		t.Fatal(err)
	}
	closeRaw(t, g)

	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "高于") {
		t.Fatalf("版本高于面板时应报错, got %v", err)
	}

	raw := openRaw(t, path)
	defer closeRaw(t, raw)
	if got := schemaVersionOf(t, raw); got != 4 {
		t.Errorf("结构版本被改动 = %d, want 4", got)
	}
	assertCount(t, raw, &Inbound{}, 1, "拒绝启动后入站")
}

// TestOpenRejectsTooOldSchema 版本低于可迁移下限时有数据：备份、报错、原库不改。
func TestOpenRejectsTooOldSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ancient.db")
	raw := openRaw(t, path)
	if err := raw.Exec("CREATE TABLE old_data (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	if err := raw.Exec("INSERT INTO old_data (name) VALUES ('legacy')").Error; err != nil {
		t.Fatal(err)
	}
	if err := raw.Exec("PRAGMA user_version = 1").Error; err != nil {
		t.Fatal(err)
	}
	closeRaw(t, raw)

	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "过旧") {
		t.Fatalf("过旧版本应报错, got %v", err)
	}

	// 原库未修改
	original := openRaw(t, path)
	defer closeRaw(t, original)
	if got := schemaVersionOf(t, original); got != 1 {
		t.Errorf("原库结构版本被改动 = %d, want 1", got)
	}
	var rows int64
	if err := original.Raw("SELECT COUNT(*) FROM old_data WHERE name = 'legacy'").Scan(&rows).Error; err != nil {
		t.Fatalf("原库数据应保留: %v", err)
	}
	if rows != 1 {
		t.Errorf("原库数据行数 = %d, want 1", rows)
	}

	// 已备份可读
	backup := fmt.Sprintf("%s.bak-%d", path, 1)
	bak := openRaw(t, backup)
	defer closeRaw(t, bak)
	if err := bak.Raw("SELECT COUNT(*) FROM old_data WHERE name = 'legacy'").Scan(&rows).Error; err != nil {
		t.Fatalf("备份应保留旧数据: %v", err)
	}
	if rows != 1 {
		t.Errorf("备份数据行数 = %d, want 1", rows)
	}
}

// TestApplyMigrationsRollsBack 迁移失败时事务回滚：版本不前进，结构改动不落库。
func TestApplyMigrationsRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollback.db")
	g := openRaw(t, path)
	defer closeRaw(t, g)
	if err := g.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Exec("PRAGMA user_version = 2").Error; err != nil {
		t.Fatal(err)
	}

	injected := errors.New("注入的迁移失败")
	list := []migration{{
		Version: 3,
		Name:    "injected-failure",
		Up: func(tx *gorm.DB) error {
			if err := tx.Exec("CREATE TABLE should_rollback (id INTEGER PRIMARY KEY)").Error; err != nil {
				return err
			}
			return injected
		},
	}}
	err := applyMigrations(g, 2, list)
	if !errors.Is(err, injected) {
		t.Fatalf("应返回注入的错误, got %v", err)
	}
	if got := schemaVersionOf(t, g); got != 2 {
		t.Errorf("失败后结构版本 = %d, want 2", got)
	}
	if n := sqliteObjectCount(t, g, "table", "should_rollback"); n != 0 {
		t.Error("失败迁移的结构改动应已回滚")
	}
	if n := sqliteObjectCount(t, g, "table", "probe"); n != 1 {
		t.Error("迁移前已有表不应受影响")
	}
}

// TestOpenCleansOrphanUserTraffic 启动时清理没有对应 InboundUser 的展示流量，
// 但不影响 TokenTraffic 里的配额累计。
func TestOpenCleansOrphanUserTraffic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orphan.db")
	g, err := Open(path)
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	user := InboundUser{InboundID: 1, Name: "alive", Credential: "{}", Enabled: true}
	if err := g.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Create(&UserTraffic{Tag: "alive", TokenID: 1, UploadBytes: 10}).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Create(&UserTraffic{Tag: "orphan", TokenID: 1, UploadBytes: 20}).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Create(&TokenTraffic{TokenID: 1, UploadBytes: 30, DownloadBytes: 40}).Error; err != nil {
		t.Fatal(err)
	}
	closeRaw(t, g)

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	defer closeRaw(t, reopened)
	var orphan int64
	reopened.Model(&UserTraffic{}).Where("tag = ?", "orphan").Count(&orphan)
	if orphan != 0 {
		t.Errorf("孤儿展示流量应已清理, got %d", orphan)
	}
	var alive int64
	reopened.Model(&UserTraffic{}).Where("tag = ?", "alive").Count(&alive)
	if alive != 1 {
		t.Errorf("有对应用户的流量不应被误删, got %d", alive)
	}
	var quota int64
	reopened.Model(&TokenTraffic{}).Where("token_id = ?", 1).Count(&quota)
	if quota != 1 {
		t.Errorf("TokenTraffic 不应受影响, got %d", quota)
	}
}

// TestOpenPragmaDSN 打开的库启用 WAL 与 busy_timeout（缓解并发读写冲突）。
func TestOpenPragmaDSN(t *testing.T) {
	g, err := Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("打开库失败: %v", err)
	}
	defer closeRaw(t, g)
	var mode string
	if err := g.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil {
		t.Fatalf("读取 journal_mode 失败: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var timeout int
	if err := g.Raw("PRAGMA busy_timeout").Scan(&timeout).Error; err != nil {
		t.Fatalf("读取 busy_timeout 失败: %v", err)
	}
	if timeout != 10000 {
		t.Errorf("busy_timeout = %d, want 10000", timeout)
	}
}

// createV2Fixture 造一个真实 v2 库：旧版入站表 + 当前其余模型 + 代表性数据 + user_version=2。
func createV2Fixture(t *testing.T, path string) {
	t.Helper()
	g := openRaw(t, path)
	defer func() {
		sqlDB, err := g.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	}()
	if err := g.AutoMigrate(
		&Admin{}, &Setting{}, &InboundUser{}, &Outbound{}, &PolicyGroup{}, &Rule{},
		&RuleSet{}, &RuleSetItem{}, &SubscriptionToken{}, &SubscriptionNode{}, &UserTraffic{}, &TokenTraffic{},
		&TrafficBucket{}, &InboundEventBucket{}, &AIProvider{}, &AIModel{}, &Certificate{}, &legacyInboundV2{},
	); err != nil {
		t.Fatalf("创建 v2 表失败: %v", err)
	}
	if n := sqliteObjectCount(t, g, "index", "idx_inbounds_listen_port"); n != 1 {
		t.Fatalf("v2 fixture 缺少全局端口唯一索引, got %d", n)
	}

	admin := Admin{Username: fixtureAdminName, PasswordHash: fixturePasswordHash}
	host := Setting{Key: SettingServerHost, Value: fixtureServerHost}
	ipv6 := Setting{Key: SettingServerIPv6, Value: fixtureServerIPv6}
	in1 := legacyInboundV2{Name: "vless-in", Protocol: "vless", Listen: "::", ListenPort: 10001, Enabled: true, Config: `{"tls":{"enabled":true}}`}
	in2 := legacyInboundV2{Name: "hy2-in", Protocol: "hysteria2", Listen: "::", ListenPort: 10002, Enabled: true, Config: `{"obfs":{"type":"salamander"}}`}
	for _, model := range []any{&admin, &host, &ipv6, &in1, &in2} {
		if err := g.Create(model).Error; err != nil {
			t.Fatalf("写入 v2 数据失败: %v", err)
		}
	}

	user := InboundUser{InboundID: in1.ID, Name: "alice", Credential: `{"uuid":"11111111-1111-1111-1111-111111111111"}`, Enabled: true}
	token := SubscriptionToken{Token: fixtureToken, Name: "alice", TrafficLimitBytes: 1 << 30}
	if err := g.Create(&user).Error; err != nil {
		t.Fatalf("写入入站用户失败: %v", err)
	}
	if err := g.Create(&token).Error; err != nil {
		t.Fatalf("写入订阅用户失败: %v", err)
	}

	outbound := Outbound{Name: "direct", Type: OutboundTypeDirect, Enabled: true}
	rule := Rule{MatchType: RuleMatchDomain, MatchMethod: RuleMethodSuffix, Value: "example.com", Outbound: "direct", Order: 1, Enabled: true}
	ruleSet := RuleSet{Name: "geosite-test"}
	policy := PolicyGroup{Name: "auto", Mode: "auto", Members: `["vless-in"]`, Enabled: true}
	for _, model := range []any{&outbound, &rule, &ruleSet, &policy} {
		if err := g.Create(model).Error; err != nil {
			t.Fatalf("写入 v2 数据失败: %v", err)
		}
	}
	item := RuleSetItem{
		RuleSetID: ruleSet.ID, Remark: "测试源",
		SingBoxURL: "https://example.com/test.srs", MihomoURL: "https://example.com/test.mrs",
		MihomoBehavior: "domain", Enabled: true,
	}
	if err := g.Create(&item).Error; err != nil {
		t.Fatalf("写入规则集内容项失败: %v", err)
	}

	node := SubscriptionNode{TokenID: token.ID, InboundID: in1.ID, InboundUserID: user.ID}
	userTraffic := UserTraffic{Tag: "alice", TokenID: token.ID, UploadBytes: 100, DownloadBytes: 200}
	tokenTraffic := TokenTraffic{TokenID: token.ID, UploadBytes: 300, DownloadBytes: 400}
	bucket := TrafficBucket{Scope: TrafficScopeTotal, SeriesKey: "", BucketStart: 1_700_000_000, UploadBytes: 500, DownloadBytes: 600}
	event := InboundEventBucket{Inbound: "vless-in", BucketStart: 1_700_000_000, Connections: 7, Errors: 2}
	for _, model := range []any{&node, &userTraffic, &tokenTraffic, &bucket, &event} {
		if err := g.Create(model).Error; err != nil {
			t.Fatalf("写入 v2 流量数据失败: %v", err)
		}
	}

	certManaged := Certificate{Name: "managed", Mode: "managed", CertPath: "certs/managed.crt", KeyPath: "certs/managed.key"}
	certPath := Certificate{Name: "path", Mode: "path", CertPath: "/etc/ssl/fullchain.pem", KeyPath: "/etc/ssl/key.pem"}
	provider := AIProvider{Name: "openai", BaseURL: "https://api.example.com/v1", APIKey: "sk-test", Enabled: true}
	if err := g.Create(&certManaged).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Create(&certPath).Error; err != nil {
		t.Fatal(err)
	}
	if err := g.Create(&provider).Error; err != nil {
		t.Fatal(err)
	}
	model := AIModel{ProviderID: provider.ID, ModelID: "gpt-test", Label: "Test", Enabled: true}
	if err := g.Create(&model).Error; err != nil {
		t.Fatal(err)
	}

	if err := g.Exec("PRAGMA user_version = 2").Error; err != nil {
		t.Fatalf("写 v2 版本号失败: %v", err)
	}
}

func openRaw(t *testing.T, path string) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开数据库 %s 失败: %v", path, err)
	}
	return g
}

func closeRaw(t *testing.T, g *gorm.DB) {
	t.Helper()
	sqlDB, err := g.DB()
	if err != nil {
		t.Fatalf("获取底层连接失败: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("关闭数据库失败: %v", err)
	}
}

func schemaVersionOf(t *testing.T, g *gorm.DB) int {
	t.Helper()
	var version int
	if err := g.Raw("PRAGMA user_version").Scan(&version).Error; err != nil {
		t.Fatalf("读取结构版本失败: %v", err)
	}
	return version
}

func settingValue(t *testing.T, g *gorm.DB, key string) string {
	t.Helper()
	var s Setting
	if err := g.First(&s, "key = ?", key).Error; err != nil {
		t.Fatalf("读取设置 %s 失败: %v", key, err)
	}
	return s.Value
}

func assertCount(t *testing.T, g *gorm.DB, model any, want int64, label string) {
	t.Helper()
	var got int64
	if err := g.Model(model).Count(&got).Error; err != nil {
		t.Fatalf("统计%s失败: %v", label, err)
	}
	if got != want {
		t.Errorf("%s数量 = %d, want %d", label, got, want)
	}
}

func sqliteObjectCount(t *testing.T, g *gorm.DB, kind, name string) int64 {
	t.Helper()
	var count int64
	if err := g.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?", kind, name).
		Scan(&count).Error; err != nil {
		t.Fatalf("查询 %s %s 失败: %v", kind, name, err)
	}
	return count
}

func hasColumn(t *testing.T, g *gorm.DB, table, column string) bool {
	t.Helper()
	var count int64
	if err := g.Raw("SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?", table, column).
		Scan(&count).Error; err != nil {
		t.Fatalf("读取表 %s 结构失败: %v", table, err)
	}
	return count > 0
}
