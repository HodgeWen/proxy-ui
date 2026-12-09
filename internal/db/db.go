// Package db 提供 SQLite 连接、GORM 全量模型与显式版本迁移。
package db

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaVersion 当前库结构版本（写在 SQLite 的 user_version 上），必须与 migrations 最后一项一致。
//
// v2：AI 供应商从单行配置改为 AIProvider（多供应商）+ AIModel（多模型）双表。
// v3：多服务器（servers 表、inbounds.server_id、同服务器内端口唯一）。
const schemaVersion = 3

// Open 打开（或创建）SQLite 数据库并执行版本迁移，库文件所在目录不存在时自动创建。
//
// 旧库按 migrations 顺序升级（当前支持 v2 → v3），迁移前自动备份为 <db>.bak-<旧版本>；
// 版本高于面板或低于可迁移下限时拒绝启动，原库不改。
func Open(path string) (*gorm.DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败: %w", err)
		}
	}
	// busy_timeout 缓解并发写锁冲突直接报错；WAL 让面板读写与内核统计写互不阻塞
	dsn := path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"
	g, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Error),
	})
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	if err := migrateDatabase(g, path); err != nil {
		if sqlDB, closeErr := g.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
		return nil, err
	}
	if err := cleanupOrphanUserTraffic(g); err != nil {
		if sqlDB, closeErr := g.DB(); closeErr == nil {
			_ = sqlDB.Close()
		}
		return nil, fmt.Errorf("清理孤儿用户流量失败: %w", err)
	}
	return g, nil
}

// allModels 返回全部需要建表的模型，供空库初始化与测试复用。
func allModels() []any {
	return []any{
		&Admin{}, &Setting{}, &Server{}, &Inbound{}, &InboundUser{}, &Outbound{}, &PolicyGroup{}, &Rule{},
		&RuleSet{}, &RuleSetItem{}, &SubscriptionToken{}, &SubscriptionNode{}, &UserTraffic{}, &TokenTraffic{},
		&TrafficBucket{}, &InboundEventBucket{}, &AIProvider{}, &AIModel{}, &Certificate{},
	}
}

// cleanupOrphanUserTraffic 删除没有对应 InboundUser 的展示流量行。
// 这些行只影响节点明细展示，历史累计仍在 TokenTraffic；不清理会被未来同名用户继承。
func cleanupOrphanUserTraffic(g *gorm.DB) error {
	result := g.Exec(`DELETE FROM user_traffics WHERE NOT EXISTS (
		SELECT 1 FROM inbound_users WHERE inbound_users.name = user_traffics.tag
	)`)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		slog.Info("已清理无对应用户的孤儿流量行", "rows", result.RowsAffected)
	}
	return nil
}

// setSchemaVersion 写入目标库结构版本。
func setSchemaVersion(g *gorm.DB, version int) error {
	if err := g.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)).Error; err != nil {
		return fmt.Errorf("写入数据库结构版本失败: %w", err)
	}
	return nil
}
