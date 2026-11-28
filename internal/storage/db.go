package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func jsonMarshal(v any) ([]byte, error)      { return json.Marshal(v) }
func jsonUnmarshal(b []byte, v any) error    { return json.Unmarshal(b, v) }

// Open 打开（并在必要时创建）SQLite 数据库，执行自动迁移。
//
// 使用纯 Go 驱动（modernc），因此可以 CGO_ENABLED=0 交叉编译。
// WAL 模式提升并发读写能力，busy_timeout 避免瞬时锁冲突直接报错。
func Open(dbPath string) (*gorm.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return nil, fmt.Errorf("创建数据库目录失败: %w", err)
	}

	dsn := fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)",
		filepath.ToSlash(dbPath),
	)

	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: false,
		NowFunc:                                  func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败: %w", err)
	}
	// SQLite 单写者模型，限制连接数避免写锁竞争。
	sqlDB.SetMaxOpenConns(8)
	sqlDB.SetMaxIdleConns(4)
	sqlDB.SetConnMaxLifetime(time.Hour)

	// 收紧数据库文件权限（仅属主可读写）。
	_ = os.Chmod(dbPath, 0o600)

	if err := db.AutoMigrate(AllModels()...); err != nil {
		return nil, fmt.Errorf("数据库迁移失败: %w", err)
	}
	if err := recordSchemaVersion(db); err != nil {
		return nil, err
	}
	return db, nil
}

// 当前数据库结构版本。后续结构变更时递增并补充迁移逻辑。
const currentSchemaVersion = 1

func recordSchemaVersion(db *gorm.DB) error {
	var count int64
	if err := db.Model(&SchemaVersion{}).Where("version = ?", currentSchemaVersion).Count(&count).Error; err != nil {
		return fmt.Errorf("检查数据库版本失败: %w", err)
	}
	if count > 0 {
		return nil
	}
	return db.Create(&SchemaVersion{Version: currentSchemaVersion, AppliedAt: time.Now().UTC()}).Error
}

// Ping 检查数据库连通性，用于系统状态页面。
func Ping(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Ping()
}
