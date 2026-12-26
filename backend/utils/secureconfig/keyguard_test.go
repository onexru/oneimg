package secureconfig

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"oneimg/backend/config"
	"oneimg/backend/models"
)

func newKeyguardDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存数据库失败: %v", err)
	}
	if err := db.AutoMigrate(&models.Buckets{}, &models.Settings{}, &models.SystemMeta{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestDecryptFallsBackToLegacyKeyAndEncryptUsesCurrent(t *testing.T) {
	const oldSecret = "old-secret-0123456789abcdefghijklmnopqrstuvwxyz"
	const newSecret = "new-secret-abcdefghijklmnopqrstuvwxyz0123456789"
	config.App = &config.Config{ConfigSecret: oldSecret}
	oldEncrypted, err := encryptString("legacy-pass")
	if err != nil {
		t.Fatalf("旧密钥加密失败: %v", err)
	}

	config.App = &config.Config{ConfigSecret: newSecret, ConfigSecretOld: []string{oldSecret}}
	if got, err := decryptString(oldEncrypted); err != nil || got != "legacy-pass" {
		t.Fatalf("旧密钥兜底解密失败: got=%q err=%v", got, err)
	}
	reEncrypted, err := encryptString("new-pass")
	if err != nil {
		t.Fatalf("新密钥加密失败: %v", err)
	}
	if _, err := decryptUsingCurrentKey(reEncrypted); err != nil {
		t.Fatalf("新密文应能用当前密钥解开: %v", err)
	}
	if _, err := decryptUsingLegacyKey(reEncrypted); err == nil {
		t.Fatal("新密文不应被旧密钥解开")
	}
}

func TestEnsureConfigKeyReadyRekeysLegacyCiphertexts(t *testing.T) {
	const oldSecret = "old-secret-0123456789abcdefghijklmnopqrstuvwxyz"
	const newSecret = "new-secret-abcdefghijklmnopqrstuvwxyz0123456789"
	db := newKeyguardDB(t)

	// 模拟旧版本实例：密钥为 oldSecret，数据库里有旧密钥加密的存储凭据与系统密钥。
	config.App = &config.Config{ConfigSecret: oldSecret}
	encryptedConfig, err := EncryptBucketConfigValues(map[string]any{
		"s3_endpoint":   "https://s3.example.com",
		"s3_access_key": "ak-old",
		"s3_secret_key": "sk-old",
	})
	if err != nil {
		t.Fatalf("加密存储配置失败: %v", err)
	}
	if err := db.Create(&models.Buckets{Name: "s3", Type: "s3", Config: encryptedConfig}).Error; err != nil {
		t.Fatalf("写入存储桶失败: %v", err)
	}
	tgToken, err := encryptString("tg-old-token")
	if err != nil {
		t.Fatalf("加密 TG Token 失败: %v", err)
	}
	if err := db.Create(&models.Settings{ID: 1, TGBotToken: tgToken}).Error; err != nil {
		t.Fatalf("写入设置失败: %v", err)
	}
	if err := EnsureConfigKeyReady(db); err != nil {
		t.Fatalf("旧库首次记录指纹失败: %v", err)
	}
	fpOld, err := readSystemMeta(db, configKeyFPMetaKey)
	if err != nil || fpOld != config.KeyFingerprintOf(oldSecret) {
		t.Fatalf("旧库指纹 = %q err=%v", fpOld, err)
	}

	// 模拟迁移：换成新密钥，但旧密钥通过 CONFIG_SECRET_OLD 带入。
	config.App = &config.Config{ConfigSecret: newSecret, ConfigSecretOld: []string{oldSecret}}
	if err := EnsureConfigKeyReady(db); err != nil {
		t.Fatalf("旧密钥自动重加密失败: %v", err)
	}
	fpNew, _ := readSystemMeta(db, configKeyFPMetaKey)
	if fpNew != config.KeyFingerprintOf(newSecret) {
		t.Fatalf("重加密后指纹未更新: %q", fpNew)
	}

	// 移除旧密钥后，数据库里的密文仍应能用当前密钥解开。
	config.App = &config.Config{ConfigSecret: newSecret}
	if err := EnsureConfigKeyReady(db); err != nil {
		t.Fatalf("移出旧密钥后应能正常启动: %v", err)
	}
	var bucket models.Buckets
	if err := db.First(&bucket).Error; err != nil {
		t.Fatalf("读取存储桶失败: %v", err)
	}
	decrypted, err := DecryptBucketConfigValues(bucket.Config)
	if err != nil {
		t.Fatalf("重加密后的配置无法解密: %v", err)
	}
	if decrypted["s3_secret_key"] != "sk-old" || decrypted["s3_access_key"] != "ak-old" {
		t.Fatalf("重加密后凭据内容异常: %#v", decrypted)
	}
	var row models.Settings
	if err := db.First(&row, 1).Error; err != nil {
		t.Fatalf("读取设置失败: %v", err)
	}
	if got, err := decryptString(row.TGBotToken); err != nil || got != "tg-old-token" {
		t.Fatalf("重加密后的 TG Token 异常: got=%q err=%v", got, err)
	}
}

func TestEnsureConfigKeyReadyRejectsMismatchWithoutLegacy(t *testing.T) {
	const oldSecret = "old-secret-0123456789abcdefghijklmnopqrstuvwxyz"
	const newSecret = "new-secret-abcdefghijklmnopqrstuvwxyz0123456789"
	db := newKeyguardDB(t)

	config.App = &config.Config{ConfigSecret: oldSecret}
	encryptedConfig, err := EncryptBucketConfigValues(map[string]any{"s3_secret_key": "sk-old"})
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if err := db.Create(&models.Buckets{Name: "s3", Type: "s3", Config: encryptedConfig}).Error; err != nil {
		t.Fatalf("写入存储桶失败: %v", err)
	}
	if err := EnsureConfigKeyReady(db); err != nil {
		t.Fatalf("记录指纹失败: %v", err)
	}

	// 换成新密钥且没有带旧密钥：必须拒绝启动并给出指引。
	config.App = &config.Config{ConfigSecret: newSecret}
	err = EnsureConfigKeyReady(db)
	if err == nil {
		t.Fatal("密钥不匹配时应拒绝启动")
	}
	for _, want := range []string{"配置密钥不匹配", "CONFIG_SECRET_OLD", "CONFIG_SECRET_RESET"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误信息缺少 %q: %s", want, err.Error())
		}
	}
	if fp, _ := readSystemMeta(db, configKeyFPMetaKey); fp != config.KeyFingerprintOf(oldSecret) {
		t.Fatalf("拒绝启动时不应改写指纹: %q", fp)
	}

	// 显式确认放弃旧数据后允许用新密钥启动。
	t.Setenv("CONFIG_SECRET_RESET", "1")
	if err := EnsureConfigKeyReady(db); err != nil {
		t.Fatalf("CONFIG_SECRET_RESET=1 应允许启动: %v", err)
	}
	if fp, _ := readSystemMeta(db, configKeyFPMetaKey); fp != config.KeyFingerprintOf(newSecret) {
		t.Fatalf("重置后指纹应更新为当前密钥: %q", fp)
	}
}
