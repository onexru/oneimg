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
	if config.App == nil {
		return errors.New("配置尚未初始化，无法校验配置密钥指纹")
	}
	current := config.CurrentKeyFingerprint()
	if current == "" {
		return errors.New("配置密钥为空，无法校验配置密钥指纹")
	}

	stored, err := readSystemMeta(db, configKeyFPMetaKey)
	if err != nil {
		return fmt.Errorf("读取配置密钥指纹失败: %w", err)
	}
	fields, encryptedStorage, err := scanEncryptedState(db)
	if err != nil {
		return fmt.Errorf("检查加密配置失败: %w", err)
	}
	count := len(fields)

	// 环境变量 / .env 中的 CONFIG_SECRET 会覆盖 data/.config_secret。升级时如果
	// 启动配置里残留了另一把密钥（比如旧 .env 或编排文件里写死的值），就会出现
	// 「data/.config_secret 明明还在，却报密钥不匹配」。这里先判断数据库到底属于
	// 哪一把：当前密钥打不开、而 data/.config_secret 能打开（或指纹吻合）时自动
	// 回退到 data/.config_secret，并保留原密钥用于解密/重加密旧密文。
	if !config.ConfigSecretResetRequested() {
		currentSecret := config.CurrentConfigSecret()
		if persisted, ok := config.PersistedConfigSecret(); ok && persisted != currentSecret {
			currentWorks := false
			if stored != "" {
				currentWorks = stored == current
			} else if count > 0 {
				currentWorks = countDecryptable(fields, currentSecret) > 0
			}
			persistedWorks := stored == config.KeyFingerprintOf(persisted)
			if !persistedWorks && stored == "" && count > 0 {
				persistedWorks = countDecryptable(fields, persisted) > 0
			}
			if !currentWorks && persistedWorks {
				oldSource := strings.TrimSpace(config.App.ConfigSecretSource)
				if oldFP, newFP, adopted := config.AdoptPersistedConfigSecret(); adopted {
					log.Printf("⚠️ 当前生效的配置密钥（来自 %s，指纹 %s）无法解开数据库，而 data/.config_secret 中的密钥（指纹 %s）与数据库匹配，已自动改用 data/.config_secret；请清空启动配置中的 CONFIG_SECRET 以消除歧义",
						oldSource, oldFP, newFP)
					current = config.CurrentKeyFingerprint()
				}
			}
		}
	}

	okCount, badFields := evaluateDecryptable(fields, config.CurrentConfigSecret())

	// 首次记录指纹（新库，或从没有指纹的旧版本升级）。
	if stored == "" {
		if count == 0 {
			if encryptedStorage {
				log.Printf("🔐 已启用加密存储但数据库中没有可校验的密文，请确认当前密钥（指纹 %s）与原实例一致", current)
			}
			return writeSystemMeta(db, configKeyFPMetaKey, current)
		}
		if okCount > 0 {
			logUndecryptableFields(badFields, count)
			return acceptCurrentKey(db, current, count, okCount)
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
				// 重加密后重新统计仍解不开的字段
				okCount, badFields = evaluateDecryptable(fields, config.CurrentConfigSecret())
			}
		}
		logUndecryptableFields(badFields, count)
		return nil
	}

	// 指纹不一致，但当前密钥确实能解开数据库里的密文（例如指纹记录过期、
	// 数据库从备份恢复）：按当前密钥继续并更新指纹，不误停。
	if okCount > 0 {
		log.Printf("⚠️ 数据库记录的密钥指纹 %s 与当前 %s 不一致，但已有 %d/%d 项密文可由当前密钥解开，按当前密钥继续并更新指纹", stored, current, okCount, count)
		logUndecryptableFields(badFields, count)
		return acceptCurrentKey(db, current, count, okCount)
	}

	// 库里没有任何密钥相关数据时可以直接换钥。
	if count == 0 && !encryptedStorage {
		log.Printf("🔐 数据库中没有密钥相关数据，配置密钥指纹由 %s 更新为 %s", stored, current)
		return writeSystemMeta(db, configKeyFPMetaKey, current)
	}
	return adoptLegacyKeyOrFail(db, stored, current, encryptedStorage)
}

// logUndecryptableFields 把解不开的字段直接点名，方便到后台对应位置重填。
func logUndecryptableFields(bad []string, total int) {
	if len(bad) == 0 {
		return
	}
	log.Printf("⚠️ 以下 %d 项密文无法用当前密钥解开（共 %d 项密文），其余配置正常；请在后台对应位置重新填写保存：%s",
		len(bad), total, strings.Join(bad, "、"))
}

// acceptCurrentKey 记录当前密钥指纹，并在存在旧密钥时顺手把旧密文重加密。
func acceptCurrentKey(db *gorm.DB, current string, total, okCount int) error {
	if err := writeSystemMeta(db, configKeyFPMetaKey, current); err != nil {
		return err
	}
	if config.HasLegacyConfigSecrets() && okCount < total {
		rewritten, err := rekeyEncryptedValues(db)
		if err != nil {
			log.Printf("⚠️ 检测到旧配置密钥，但部分密文无法重加密：%v", err)
		} else if rewritten > 0 {
			log.Printf("🔐 已将 %d 项旧密钥密文重新加密为当前密钥", rewritten)
		}
	}
	return nil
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
	source := "未知来源"
	if config.App != nil && config.App.ConfigSecretSource != "" {
		source = config.App.ConfigSecretSource
	}
	var b strings.Builder
	b.WriteString("配置密钥不匹配，已停止启动以避免继续写入无法解密的数据。\n")
	fmt.Fprintf(&b, "  数据库记录的密钥指纹: %s\n", stored)
	fmt.Fprintf(&b, "  当前生效的密钥指纹: %s（来源：%s）\n", current, source)
	if detail != nil {
		fmt.Fprintf(&b, "  自动重加密失败: %v\n", detail)
	}
	if persisted, ok := config.PersistedConfigSecret(); ok {
		persistedFP := config.KeyFingerprintOf(persisted)
		if persistedFP == current {
			b.WriteString("  data/.config_secret 中的密钥与当前生效的一致，但它无法解开数据库密文。\n")
		} else {
			fmt.Fprintf(&b, "  data/.config_secret 中另有一把密钥（指纹 %s），它也无法解开数据库密文。\n", persistedFP)
			b.WriteString("  提示：环境变量 / .env 中的 CONFIG_SECRET 优先级高于 data/.config_secret，请确认启动配置里是否残留了另一把密钥。\n")
		}
	} else {
		b.WriteString("  未找到可用的 data/.config_secret（或文件为空）。\n")
	}
	b.WriteString("这通常发生在迁移后只带走了数据库、却没带原实例的密钥（data/.config_secret 或 CONFIG_SECRET）。\n")
	b.WriteString("修复方法（任选其一）：\n")
	b.WriteString("  1. 找到原实例真正用于加密数据库的密钥（旧 .env 里的 CONFIG_SECRET、旧 data/.config_secret 或备份）：\n")
	b.WriteString("     把它放进 data/.config_secret.old（每行一个）或设置 CONFIG_SECRET_OLD=旧密钥，重启后会自动重加密；\n")
	b.WriteString("     若直接用原密钥替换正式密钥，请同时清空环境变量 / .env 中的 CONFIG_SECRET，避免它继续覆盖文件。\n")
	b.WriteString("  2. 确认旧密钥已丢失、可以放弃旧的加密数据：设置 CONFIG_SECRET_RESET=1 启动一次；\n")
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

// encryptedField 记录一条 enc:v1 密文及其所在位置，便于启动日志直接列出
// 哪些字段无法解密，不用管理员逐个存储去试探。
type encryptedField struct {
	where  string
	cipher string
}

// scanEncryptedState 收集数据库里全部 enc:v1 密文（用于逐条试解，避免只抽一条
// 恰好抽到历史残留密文而误判整库密钥不匹配），同时读取「加密存储」开关：
// 开启时即使没有数据库密文，密钥仍然影响图片文件。
func scanEncryptedState(db *gorm.DB) (fields []encryptedField, encryptedStorage bool, err error) {
	var buckets []models.Buckets
	if err = db.Select("id", "config").Find(&buckets).Error; err != nil {
		return nil, false, err
	}
	for _, bucket := range buckets {
		label := fmt.Sprintf("存储源 #%d", bucket.Id)
		if strings.TrimSpace(bucket.Name) != "" {
			label += "「" + strings.TrimSpace(bucket.Name) + "」"
		}
		for key, value := range bucket.Config {
			if !IsBucketSensitiveKey(key) {
				continue
			}
			text := strings.TrimSpace(toString(value))
			if IsEncryptedValue(text) {
				fields = append(fields, encryptedField{where: label + "." + key, cipher: text})
			}
		}
	}

	var row models.Settings
	result := db.Select("id", "tg_bot_token", "oidc_client_secret", "turnstile_secret_key", "cloudflare_api_token", "encrypted_storage").
		Where("id = ?", 1).Limit(1).Find(&row)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected == 0 {
		return fields, false, nil
	}
	encryptedStorage = row.EncryptedStorage
	for i, value := range settingsSecretValues(&row) {
		text := strings.TrimSpace(value)
		if IsEncryptedValue(text) {
			fields = append(fields, encryptedField{where: "系统设置." + settingsSecretColumns()[i], cipher: text})
		}
	}
	return fields, encryptedStorage, nil
}

// evaluateDecryptable 用指定密钥逐条试解，返回能解开/无法解开的字段位置。
func evaluateDecryptable(fields []encryptedField, secret string) (ok int, bad []string) {
	for _, field := range fields {
		if _, err := decryptWithSecret(field.cipher, secret); err == nil {
			ok++
			continue
		}
		bad = append(bad, field.where)
	}
	return ok, bad
}

func countDecryptable(fields []encryptedField, secret string) int {
	ok, _ := evaluateDecryptable(fields, secret)
	return ok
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
