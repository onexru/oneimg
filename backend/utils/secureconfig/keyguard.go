package secureconfig

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"oneimg/backend/config"
	"oneimg/backend/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// configKeyFPMetaKey 在 system_meta 表记录「上次成功使用本库时」的配置密钥指纹。
// 只存不可逆指纹，不存密钥本身。
const configKeyFPMetaKey = "config_key_fingerprint"

// EnsureConfigKeyReady 在启动阶段校验数据库与当前 CONFIG_SECRET 是否匹配。
//
// 迁移场景的根因：密文在数据库里，密钥却在数据库外的 data/.config_secret（或 CONFIG_SECRET）。
// 只迁数据库、没带密钥时，旧版会静默生成新密钥继续跑，结果是：
//   - 存储配置/系统密钥解密失败，却仍显示「已配置」；
//   - 若开启了加密存储，新上传的文件会用新密钥，与历史加密图片混成两套密钥。
//
// 这里在写入任何新数据之前做三件事：
//  1. 比对指纹（旧库没有指纹时用现有密文试解一次）；
//  2. 配置了旧密钥（CONFIG_SECRET_OLD / data/.config_secret.old）时，
//     自动把数据库里的旧密文重加密为当前密钥；
//  3. 无法解密且没有旧密钥时拒绝启动，并给出恢复步骤；确认放弃旧数据时可设
//     CONFIG_SECRET_RESET=1 强制用新密钥启动。
func EnsureConfigKeyReady(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	current := config.CurrentKeyFingerprint()
	if current == "" {
		return errors.New("配置密钥为空，无法校验配置密钥指纹")
	}

	stored, err := readSystemMeta(db, configKeyFPMetaKey)
	if err != nil {
		return fmt.Errorf("读取配置密钥指纹失败: %w", err)
	}
	count, firstCipher, encryptedStorage, err := scanEncryptedState(db)
	if err != nil {
		return fmt.Errorf("检查加密配置失败: %w", err)
	}

	// 首次记录指纹（新库，或从没有指纹的旧版本升级）。
	if stored == "" {
		if count == 0 {
			if encryptedStorage {
				log.Printf("🔐 已启用加密存储但数据库中没有可校验的密文，请确认当前密钥（指纹 %s）与原实例一致", current)
			}
			return writeSystemMeta(db, configKeyFPMetaKey, current)
		}
		if _, err := decryptUsingCurrentKey(firstCipher); err == nil {
			return writeSystemMeta(db, configKeyFPMetaKey, current)
		}
		return adoptLegacyKeyOrFail(db, "（旧版本未记录）", current, encryptedStorage)
	}

	if stored == current {
		// 指纹一致，仍可能残留旧密钥写入的字段（例如中途手动换过密钥）；
		// 只要配置了旧密钥就顺手清理成当前密钥。
		if config.HasLegacyConfigSecrets() {
			rewritten, err := rekeyEncryptedValues(db)
			if err != nil {
				log.Printf("⚠️ 检测到旧配置密钥，但部分密文无法重加密：%v", err)
			} else if rewritten > 0 {
				log.Printf("🔐 已将 %d 项旧密钥密文重新加密为当前密钥", rewritten)
			}
		}
		return nil
	}

	// 指纹不一致：库里没有任何密钥相关数据时可以直接换钥。
	if count == 0 && !encryptedStorage {
		log.Printf("🔐 数据库中没有密钥相关数据，配置密钥指纹由 %s 更新为 %s", stored, current)
		return writeSystemMeta(db, configKeyFPMetaKey, current)
	}
	return adoptLegacyKeyOrFail(db, stored, current, encryptedStorage)
}

// adoptLegacyKeyOrFail 在指纹不匹配时尝试用旧密钥重加密；无旧密钥可用则报错退出。
func adoptLegacyKeyOrFail(db *gorm.DB, stored, current string, encryptedStorage bool) error {
	if config.HasLegacyConfigSecrets() {
		rewritten, err := rekeyEncryptedValues(db)
		if err == nil {
			if err := writeSystemMeta(db, configKeyFPMetaKey, current); err != nil {
				return err
			}
			log.Printf("🔐 已用旧密钥将 %d 项数据库密文重新加密为当前密钥（指纹 %s）", rewritten, current)
			if encryptedStorage {
				log.Printf("📦 已开启加密存储：历史加密图片仍依赖旧密钥解密，请保留 data/.config_secret.old 或 CONFIG_SECRET_OLD")
			}
			return nil
		}
		if config.ConfigSecretResetRequested() {
			log.Printf("⚠️ CONFIG_SECRET_RESET=1：旧密钥重加密失败（%v），忽略指纹不匹配，继续用当前密钥启动", err)
			return writeSystemMeta(db, configKeyFPMetaKey, current)
		}
		return keyMismatchError(stored, current, err)
	}
	if config.ConfigSecretResetRequested() {
		log.Printf("⚠️ CONFIG_SECRET_RESET=1：忽略配置密钥指纹不匹配，继续用当前密钥启动；旧密文将无法解密，请在后台重新填写存储凭据")
		return writeSystemMeta(db, configKeyFPMetaKey, current)
	}
	return keyMismatchError(stored, current, nil)
}

func keyMismatchError(stored, current string, detail error) error {
	var b strings.Builder
	b.WriteString("配置密钥不匹配，已停止启动以避免继续写入无法解密的数据。\n")
	fmt.Fprintf(&b, "  数据库记录的密钥指纹: %s\n", stored)
	fmt.Fprintf(&b, "  当前生效的密钥指纹: %s\n", current)
	if detail != nil {
		fmt.Fprintf(&b, "  自动重加密失败: %v\n", detail)
	}
	b.WriteString("这通常发生在迁移后只带走了数据库、却没带原实例的密钥（data/.config_secret 或 CONFIG_SECRET）。\n")
	b.WriteString("修复方法（任选其一）：\n")
	b.WriteString("  1. 把原实例的 data/.config_secret（或原 CONFIG_SECRET）复制到新实例后重启；\n")
	b.WriteString("     若新实例显式设置了 CONFIG_SECRET，它会覆盖 data/.config_secret，请清空或改成原值；\n")
	b.WriteString("  2. 若想换用当前新密钥：把旧密钥写入 data/.config_secret.old（每行一个）或设置 CONFIG_SECRET_OLD=旧密钥，重启后会自动重加密数据库密文；\n")
	b.WriteString("     开启了「加密存储」时请保留该旧密钥，历史加密图片需要它才能解密；\n")
	b.WriteString("  3. 确认旧密钥已丢失、可以放弃旧的加密数据：设置 CONFIG_SECRET_RESET=1 启动一次；\n")
	b.WriteString("     存储配置里的凭据需要到后台重新填写完整，已加密的历史图片将无法恢复。")
	return errors.New(b.String())
}

func readSystemMeta(db *gorm.DB, key string) (string, error) {
	var meta models.SystemMeta
	result := db.Where("meta_key = ?", key).Limit(1).Find(&meta)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "", nil
	}
	return strings.TrimSpace(meta.Value), nil
}

func writeSystemMeta(db *gorm.DB, key, value string) error {
	meta := models.SystemMeta{Key: key, Value: value}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "meta_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"meta_value"}),
	}).Create(&meta).Error
}

// scanEncryptedState 统计数据库里的 enc:v1 密文数量（并取一条用于试解），
// 同时读取「加密存储」开关：开启时即使没有数据库密文，密钥仍然影响图片文件。
func scanEncryptedState(db *gorm.DB) (count int, first string, encryptedStorage bool, err error) {
	var buckets []models.Buckets
	if err = db.Select("id", "config").Find(&buckets).Error; err != nil {
		return 0, "", false, err
	}
	for _, bucket := range buckets {
		for key, value := range bucket.Config {
			if !IsBucketSensitiveKey(key) {
				continue
			}
			text := strings.TrimSpace(toString(value))
			if IsEncryptedValue(text) {
				count++
				if first == "" {
					first = text
				}
			}
		}
	}

	var row models.Settings
	result := db.Select("id", "tg_bot_token", "oidc_client_secret", "turnstile_secret_key", "cloudflare_api_token", "encrypted_storage").
		Where("id = ?", 1).Limit(1).Find(&row)
	if result.Error != nil {
		return 0, "", false, result.Error
	}
	if result.RowsAffected == 0 {
		return count, first, false, nil
	}
	encryptedStorage = row.EncryptedStorage
	for _, value := range settingsSecretValues(&row) {
		text := strings.TrimSpace(value)
		if IsEncryptedValue(text) {
			count++
			if first == "" {
				first = text
			}
		}
	}
	return count, first, encryptedStorage, nil
}

func settingsSecretValues(row *models.Settings) []string {
	return []string{row.TGBotToken, row.OIDCClientSecret, row.TurnstileSecret, row.CloudflareAPIToken}
}

func settingsSecretColumns() []string {
	return []string{"tg_bot_token", "oidc_client_secret", "turnstile_secret_key", "cloudflare_api_token"}
}

// rekeyEncryptedValues 把数据库中仍由旧密钥加密的配置字段重新加密为当前密钥。
// 任何一项解不开都会整体回滚并报错，避免留下「半新半旧」的密文。
func rekeyEncryptedValues(db *gorm.DB) (int, error) {
	rewritten := 0
	err := db.Transaction(func(tx *gorm.DB) error {
		var failures []string

		var buckets []models.Buckets
		if err := tx.Find(&buckets).Error; err != nil {
			return err
		}
		for _, bucket := range buckets {
			cfg := make(map[string]any, len(bucket.Config))
			for key, value := range bucket.Config {
				cfg[key] = value
			}
			changed := false
			for key, value := range cfg {
				if !IsBucketSensitiveKey(key) {
					continue
				}
				cipherText := strings.TrimSpace(toString(value))
				if !IsEncryptedValue(cipherText) {
					continue
				}
				if _, err := decryptUsingCurrentKey(cipherText); err == nil {
					continue
				}
				plain, err := decryptUsingLegacyKey(cipherText)
				if err != nil {
					failures = append(failures, fmt.Sprintf("buckets#%d.%s", bucket.Id, key))
					continue
				}
				encrypted, err := encryptString(plain)
				if err != nil {
					return err
				}
				cfg[key] = encrypted
				changed = true
				rewritten++
			}
			if changed {
				// Config 带 serializer:json，需走结构体字段才能正确序列化写入。
				if err := tx.Model(&models.Buckets{}).Where("id = ?", bucket.Id).
					Select("config").Updates(&models.Buckets{Config: cfg}).Error; err != nil {
					return err
				}
			}
		}

		var row models.Settings
		if err := tx.Where("id = ?", 1).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if len(failures) > 0 {
					return fmt.Errorf("以下密文无法用当前或旧密钥解密：%s", strings.Join(failures, "、"))
				}
				return nil
			}
			return err
		}
		values := settingsSecretValues(&row)
		columns := settingsSecretColumns()
		updates := map[string]any{}
		for i, column := range columns {
			cipherText := strings.TrimSpace(values[i])
			if !IsEncryptedValue(cipherText) {
				continue
			}
			if _, err := decryptUsingCurrentKey(cipherText); err == nil {
				continue
			}
			plain, err := decryptUsingLegacyKey(cipherText)
			if err != nil {
				failures = append(failures, "settings."+column)
				continue
			}
			encrypted, err := encryptString(plain)
			if err != nil {
				return err
			}
			updates[column] = encrypted
			rewritten++
		}
		if len(updates) > 0 {
			if err := tx.Model(&models.Settings{}).Where("id = ?", 1).Updates(updates).Error; err != nil {
				return err
			}
		}
		if len(failures) > 0 {
			return fmt.Errorf("以下密文无法用当前或旧密钥解密：%s", strings.Join(failures, "、"))
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return rewritten, nil
}
