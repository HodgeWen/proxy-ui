package db

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
)

// migration 一次库结构升级：Version 为升级后的目标版本，Up 在事务内执行且必须幂等。
//
// 已发布的迁移不允许修改，只能追加新版本；结构差异只出现在这里，业务代码不判断旧结构。
type migration struct {
	Version int
	Name    string
	Up      func(tx *gorm.DB) error
}

// migrations 已发布的迁移，按 Version 严格升序；最后一项必须等于 schemaVersion。
var migrations = []migration{
	{Version: 3, Name: "multi-server", Up: migrateV3},
}

// minSupportedVersion 支持自动迁移的最低库结构版本（首条迁移的前一版），更旧的库不做兼容。
const minSupportedVersion = 2

// migrateDatabase 按 PRAGMA user_version 初始化或升级库结构。
//
// 空库直接建表并标记当前版本；版本相符不做任何结构变更；升级前先备份，
// 每个迁移与版本写入在同一事务内，失败回滚到迁移前并保留备份。
func migrateDatabase(g *gorm.DB, path string) error {
	if err := validateMigrations(migrations); err != nil {
		return err
	}
	version, err := readSchemaVersion(g)
	if err != nil {
		return err
	}
	empty, err := databaseEmpty(g)
	if err != nil {
		return err
	}
	if empty {
		if err := g.Transaction(func(tx *gorm.DB) error {
			if err := tx.AutoMigrate(allModels()...); err != nil {
				return fmt.Errorf("创建数据表失败: %w", err)
			}
			return setSchemaVersion(tx, schemaVersion)
		}); err != nil {
			return fmt.Errorf("初始化数据库失败: %w", err)
		}
		slog.Info("已初始化数据库", "db", path, "version", schemaVersion)
		return nil
	}
	if version == schemaVersion {
		return nil
	}
	if version > schemaVersion {
		return fmt.Errorf(
			"数据库结构版本 v%d 高于面板支持的 v%d，请升级面板后再启动（数据库未修改）",
			version, schemaVersion,
		)
	}
	if version < minSupportedVersion {
		backup, err := backupDatabase(g, path, version)
		if err != nil {
			return fmt.Errorf(
				"数据库结构版本 v%d 过旧（最低支持 v%d），备份失败: %w",
				version, minSupportedVersion, err,
			)
		}
		return fmt.Errorf(
			"数据库结构版本 v%d 过旧，不支持自动迁移（最低支持 v%d）；原库未修改，已备份到 %s",
			version, minSupportedVersion, backup,
		)
	}

	backup, err := backupDatabase(g, path, version)
	if err != nil {
		return fmt.Errorf("迁移前备份数据库失败: %w", err)
	}
	slog.Info("开始数据库迁移", "db", path, "from", version, "to", schemaVersion, "backup", backup)
	if err := applyMigrations(g, version, migrations); err != nil {
		return err
	}
	return nil
}

// applyMigrations 依次执行高于 from 的迁移，每个迁移与版本写入在同一事务内提交。
func applyMigrations(g *gorm.DB, from int, list []migration) error {
	version := from
	for _, m := range list {
		if m.Version <= version {
			continue
		}
		err := g.Transaction(func(tx *gorm.DB) error {
			if err := m.Up(tx); err != nil {
				return err
			}
			return setSchemaVersion(tx, m.Version)
		})
		if err != nil {
			return fmt.Errorf(
				"数据库迁移 v%d → v%d（%s）失败，已回滚到 v%d: %w",
				version, m.Version, m.Name, version, err,
			)
		}
		slog.Info("数据库迁移完成", "from", version, "to", m.Version, "name", m.Name)
		version = m.Version
	}
	return nil
}

// validateMigrations 校验注册表：版本严格升序、字段完整、最后一项与 schemaVersion 一致。
func validateMigrations(list []migration) error {
	if len(list) == 0 {
		return fmt.Errorf("迁移注册表为空")
	}
	if list[0].Version != minSupportedVersion+1 {
		return fmt.Errorf(
			"首个迁移版本 v%d 应为 v%d（最低支持版本 v%d）",
			list[0].Version, minSupportedVersion+1, minSupportedVersion,
		)
	}
	prev := 0
	for _, m := range list {
		if m.Version <= prev {
			return fmt.Errorf("迁移版本必须严格递增：v%d 出现在 v%d 之后", m.Version, prev)
		}
		if m.Name == "" || m.Up == nil {
			return fmt.Errorf("迁移 v%d 缺少名称或 Up 函数", m.Version)
		}
		prev = m.Version
	}
	if prev != schemaVersion {
		return fmt.Errorf("迁移注册表最后版本 v%d 与 schemaVersion v%d 不一致", prev, schemaVersion)
	}
	return nil
}

// migrateV3 多服务器结构：新建 servers 表，入站增加 server_id（旧数据归本机 0），
// 全局端口唯一索引换成同服务器内端口唯一。其余表与数据不动。
func migrateV3(tx *gorm.DB) error {
	if err := tx.Exec("DROP INDEX IF EXISTS idx_inbounds_listen_port").Error; err != nil {
		return fmt.Errorf("删除旧端口唯一索引失败: %w", err)
	}
	if err := tx.AutoMigrate(&Server{}, &Inbound{}); err != nil {
		return fmt.Errorf("创建多服务器结构失败: %w", err)
	}
	if err := tx.Exec("UPDATE inbounds SET server_id = 0 WHERE server_id IS NULL").Error; err != nil {
		return fmt.Errorf("回填入站服务器归属失败: %w", err)
	}
	return nil
}

// backupDatabase 用 VACUUM INTO 生成主库快照（含 WAL 中已提交的数据），目标已存在时追加时间戳。
func backupDatabase(g *gorm.DB, path string, version int) (string, error) {
	target := fmt.Sprintf("%s.bak-%d", path, version)
	if _, err := os.Stat(target); err == nil {
		target = fmt.Sprintf("%s.bak-%d-%s", path, version, time.Now().Format("20060102-150405.000000000"))
	}
	stmt := fmt.Sprintf("VACUUM INTO '%s'", strings.ReplaceAll(target, "'", "''"))
	if err := g.Exec(stmt).Error; err != nil {
		return "", fmt.Errorf("备份到 %s 失败: %w", target, err)
	}
	return target, nil
}

// readSchemaVersion 读取 SQLite 的 PRAGMA user_version。
func readSchemaVersion(g *gorm.DB) (int, error) {
	var version int
	if err := g.Raw("PRAGMA user_version").Scan(&version).Error; err != nil {
		return 0, fmt.Errorf("读取数据库结构版本失败: %w", err)
	}
	return version, nil
}

// databaseEmpty 判断库里是否还没有业务对象（sqlite_ 前缀为 SQLite 内部对象）。
func databaseEmpty(g *gorm.DB) (bool, error) {
	var count int64
	if err := g.Raw(
		"SELECT COUNT(*) FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%'",
	).Scan(&count).Error; err != nil {
		return false, fmt.Errorf("读取数据库表失败: %w", err)
	}
	return count == 0, nil
}
