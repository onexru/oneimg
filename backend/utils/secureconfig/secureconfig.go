package secureconfig

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"oneimg/backend/config"
	"oneimg/backend/models"
	"oneimg/backend/utils/verifypolicy"

	"golang.org/x/crypto/bcrypt"
)

const encryptedPrefix = "enc:v1:"

var bucketSensitiveKeys = map[string]struct{}{
	"s3_access_key": {},
	"s3_secret_key": {},
	"r2_access_key": {},
	"r2_secret_key": {},
	"ftp_user":      {},
	"ftp_pass":      {},
	"webdav_user":   {},
	"webdav_pass":   {},
	"tg_bot_token":  {},
}

var bucketPlaintextDisplayKeys = map[string]struct{}{
	"ftp_user":    {},
	"webdav_user": {},
}

var settingsSensitiveKeys = map[string]struct{}{
	"api_token":            {},
	"tg_bot_token":         {},
	"oidc_client_secret":   {},
	"turnstile_secret_key": {},
	"cloudflare_api_token": {},
}

func EncryptBucketConfigValues(configMap map[string]any) (map[string]any, error) {
	return encryptMapValues(configMap, bucketSensitiveKeys)
}

func DecryptBucketConfigValues(configMap map[string]any) (map[string]any, error) {
	return decryptMapValues(configMap, bucketSensitiveKeys)
}

// MaskBucketConfigValues 生成返回给前端的配置：口令/密钥一律脱敏，只回显
// 是否已配置；Username 这类需要编辑时看清的字段解密后明文回显（库里仍加密）。
// 密文无法解开时（例如数据库与密钥来自不同实例）标记 <key>_unreadable，
// 前端据此提示重新填写，而不是继续显示「已配置」。
func MaskBucketConfigValues(configMap map[string]any) map[string]any {
	result := make(map[string]any, len(configMap))
	for key, value := range configMap {
		if _, plaintext := bucketPlaintextDisplayKeys[key]; plaintext {
			text := strings.TrimSpace(toString(value))
			if IsEncryptedValue(text) {
				decrypted, err := decryptString(text)
				if err != nil {
					// 解不开（密钥更换等）时不把密文当明文展示，按未配置处理
					result[key] = ""
					result[key+"_unreadable"] = true
					continue
				}
				text = decrypted
			}
			result[key] = text
			continue
		}
		result[key] = value
		if _, ok := bucketSensitiveKeys[key]; ok {
			strVal := strings.TrimSpace(toString(value))
			if strVal != "" {
				result[key] = ConfiguredStatus
				result[key+"_configured"] = true
				if IsEncryptedValue(strVal) {
					if _, err := decryptString(strVal); err != nil {
						result[key+"_unreadable"] = true
					}
				}
			} else {
				result[key] = ""
				result[key+"_configured"] = false
			}
		}
	}
	return result
}

func IsBucketSensitiveKey(key string) bool {
	_, ok := bucketSensitiveKeys[key]
	return ok
}

func IsSettingsSensitiveKey(key string) bool {
	_, ok := settingsSensitiveKeys[key]
	return ok
}

const ConfiguredStatus = ""

// settingSecretState 返回敏感字段是否已配置、以及密文能否用当前密钥解开。
// 与存储配置一致：解不开时仍视为「已配置」（保存时留空不会覆盖），但额外标记
// <字段>_unreadable，前端提示管理员重新填写。
func settingSecretState(value string) (configured, unreadable bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false, false
	}
	if IsEncryptedValue(trimmed) {
		if _, err := decryptString(trimmed); err != nil {
			return true, true
		}
	}
	return true, false
}

func SanitizeSettingsForResponse(setting models.Settings) map[string]any {
	tgConfigured, tgUnreadable := settingSecretState(setting.TGBotToken)
	tgBotTokenStatus := ""
	if tgConfigured {
		tgBotTokenStatus = ConfiguredStatus
	}

	apiTokenStatus := ""
	if strings.TrimSpace(setting.APITokenHash) != "" {
		apiTokenStatus = ConfiguredStatus
	}
	oidcConfigured, oidcUnreadable := settingSecretState(setting.OIDCClientSecret)
	oidcClientSecretStatus := ""
	if oidcConfigured {
		oidcClientSecretStatus = ConfiguredStatus
	}
	turnstileConfigured, turnstileUnreadable := settingSecretState(setting.TurnstileSecret)
	turnstileSecretStatus := ""
	if turnstileConfigured {
		turnstileSecretStatus = ConfiguredStatus
	}
	cloudflareConfigured, cloudflareUnreadable := settingSecretState(setting.CloudflareAPIToken)
	cloudflareAPITokenStatus := ""
	if cloudflareConfigured {
		cloudflareAPITokenStatus = ConfiguredStatus
	}

	return map[string]any{
		"id":             setting.ID,
		"compress_image": setting.CompressImage,
		"save_webp":      setting.SaveWebp,
		"thumbnail":      setting.Thumbnail,
		"tourist":        setting.Tourist,
		"tg_notice":      setting.TGNotice,
		// 返回管理员「选中的」方式，而不是实际生效的方式 —— 否则配置不完整时
		// 下拉框会自己跳成 cap-pow，管理员以为自己的选择没保存。
		// 实际生效值单独放在 verify_method_effective 里，供前端提示已回退。
		"verify_method":                   models.EffectiveVerifyMethod(setting),
		"verify_method_effective":         verifypolicy.EffectiveMethod(setting),
		"turnstile_site_key":              setting.TurnstileSiteKey,
		"turnstile_secret_key":            turnstileSecretStatus,
		"turnstile_secret_key_configured": turnstileConfigured,
		"turnstile_secret_key_unreadable": turnstileUnreadable,
		"cloudflare_api_token":            cloudflareAPITokenStatus,
		"cloudflare_api_token_configured": cloudflareConfigured,
		"cloudflare_api_token_unreadable": cloudflareUnreadable,
		"cloudflare_account_id":           setting.CloudflareAccountID,
		"cappow_difficulty":               setting.CappowDifficulty,
		"tg_bot_token":                    tgBotTokenStatus,
		"tg_bot_token_configured":         tgConfigured,
		"tg_bot_token_unreadable":         tgUnreadable,
		"tg_receivers":                    setting.TGReceivers,
		"tg_notice_text":                  setting.TGNoticeText,
		"start_api":                       setting.StartAPI,
		"random_graph":                    setting.RandomGraph,
		"start_register":                  setting.StartRegister,
		"api_token":                       apiTokenStatus,
		"api_token_configured":            strings.TrimSpace(setting.APITokenHash) != "",
		"save_original_name":              setting.SaveOriginalName,
		"default_storage":                 setting.DefaultStorage,
		"guest_storage":                   setting.GuestStorage,
		"multi_storage_sync":              setting.MultiStorageSync,
		"encrypted_storage":               setting.EncryptedStorage,
		"oidc_enable":                     setting.OIDCEnable,
		"oidc_issuer":                     setting.OIDCIssuer,
		"oidc_client_id":                  setting.OIDCClientID,
		"oidc_client_secret":              oidcClientSecretStatus,
		"oidc_client_secret_configured":   oidcConfigured,
		"oidc_client_secret_unreadable":   oidcUnreadable,
		"oidc_redirect_url":               setting.OIDCRedirectURL,
		"oidc_scopes":                     setting.OIDCScopes,
		"oidc_username_claim":             setting.OIDCUsernameClaim,
		"oidc_display_name":               setting.OIDCDisplayName,
		"oidc_auto_provision":             setting.OIDCAutoProvision,
		"oidc_super_admin_username":       setting.OIDCSuperAdminUsername,
		"cas_enable":                      setting.CASEnable,
		"cas_server_url":                  setting.CASServerURL,
		"cas_service_url":                 setting.CASServiceURL,
		"cas_display_name":                setting.CASDisplayName,
		"cas_auto_provision":              setting.CASAutoProvision,
		"cas_super_admin_username":        setting.CASSuperAdminUsername,
		"max_file_size":                   setting.MaxFileSize,
		"default_user_quota":              setting.DefaultUserQuota,
		"allowed_types":                   setting.AllowedTypes,
		"public_image_domain":             setting.PublicImageDomain,
		"watermark_enable":                setting.WatermarkEnable,
		"watermark_text":                  setting.WatermarkText,
		"watermark_pos":                   setting.WatermarkPos,
		"watermark_size":                  setting.WatermarkSize,
		"watermark_color":                 setting.WatermarkColor,
		"watermark_opac":                  setting.WatermarkOpac,
		"referer_white_enable":            setting.RefererWhiteEnable,
		"referer_white_list":              setting.RefererWhiteList,
		"seo_title":                       setting.SEOTitle,
		"seo_description":                 setting.SEODescription,
		"seo_keywords":                    setting.SEOKeywords,
		"seo_icp":                         setting.SEOICP,
		"public_security":                 setting.PublicSecurity,
		"seo_icon":                        setting.SEOicon,
		"default_path":                    setting.DefaultPath,
		"file_name":                       setting.FileName,
	}
}

func NormalizeSettingValue(key string, value any) (any, error) {
	if _, ok := settingsSensitiveKeys[key]; !ok {
		return value, nil
	}

	strValue := strings.TrimSpace(toString(value))
	if strValue == "" || strValue == ConfiguredStatus {
		return nil, nil
	}

	if key == "api_token" {
		hash, err := bcrypt.GenerateFromPassword([]byte(strValue), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		return string(hash), nil
	}

	return encryptString(strValue)
}

func CompareSecretHash(hashValue, rawValue string) bool {
	if strings.TrimSpace(hashValue) == "" || strings.TrimSpace(rawValue) == "" {
		return false
	}
	err := bcrypt.CompareHashAndPassword([]byte(hashValue), []byte(rawValue))
	return err == nil
}

// HashSecret 使用 bcrypt 对明文密钥做单向哈希（用于 api_token 等敏感值的存储）
func HashSecret(rawValue string) (string, error) {
	trimmed := strings.TrimSpace(rawValue)
	if trimmed == "" {
		return "", nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(trimmed), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func TryMigrateSettingsSecrets(setting *models.Settings) (bool, error) {
	changed := false

	if strings.TrimSpace(setting.TGBotToken) != "" && !IsEncryptedValue(setting.TGBotToken) {
		encrypted, err := encryptString(setting.TGBotToken)
		if err != nil {
			return false, err
		}
		setting.TGBotToken = encrypted
		changed = true
	}

	if strings.TrimSpace(setting.OIDCClientSecret) != "" && !IsEncryptedValue(setting.OIDCClientSecret) {
		encrypted, err := encryptString(setting.OIDCClientSecret)
		if err != nil {
			return false, err
		}
		setting.OIDCClientSecret = encrypted
		changed = true
	}

	if strings.TrimSpace(setting.TurnstileSecret) != "" && !IsEncryptedValue(setting.TurnstileSecret) {
		encrypted, err := encryptString(setting.TurnstileSecret)
		if err != nil {
			return false, err
		}
		setting.TurnstileSecret = encrypted
		changed = true
	}

	if strings.TrimSpace(setting.CloudflareAPIToken) != "" && !IsEncryptedValue(setting.CloudflareAPIToken) {
		encrypted, err := encryptString(setting.CloudflareAPIToken)
		if err != nil {
			return false, err
		}
		setting.CloudflareAPIToken = encrypted
		changed = true
	}

	if strings.TrimSpace(setting.APIToken) != "" && strings.TrimSpace(setting.APITokenHash) == "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(setting.APIToken), bcrypt.DefaultCost)
		if err != nil {
			return false, err
		}
		setting.APITokenHash = string(hash)
		setting.APIToken = ""
		changed = true
	}

	return changed, nil
}

func DecryptSettingValue(key, value string) (string, error) {
	if !IsSettingsSensitiveKey(key) {
		return value, nil
	}
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || !IsEncryptedValue(trimmed) {
		return value, nil
	}
	return decryptString(trimmed)
}

func IsEncryptedValue(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), encryptedPrefix)
}

func GetString(configMap map[string]any, key string) string {
	if configMap == nil {
		return ""
	}
	value := toString(configMap[key])
	if value == "" {
		return ""
	}

	if IsBucketSensitiveKey(key) && IsEncryptedValue(value) {
		decrypted, err := decryptString(value)
		if err != nil {
			// 密钥不匹配时不要把密文当明文发给远端存储，按缺失凭据处理。
			return ""
		}
		return decrypted
	}

	return value
}

func GetInt(configMap map[string]any, key string) int {
	if configMap == nil {
		return 0
	}
	switch value := configMap[key].(type) {
	case int:
		return value
	case int32:
		return int(value)
	case int64:
		return int(value)
	case float64:
		return int(value)
	case float32:
		return int(value)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err == nil {
			return parsed
		}
	}
	return 0
}

func encryptMapValues(configMap map[string]any, sensitiveKeys map[string]struct{}) (map[string]any, error) {
	result := make(map[string]any, len(configMap))
	for key, value := range configMap {
		result[key] = value
		if _, ok := sensitiveKeys[key]; !ok {
			continue
		}
		stringValue := strings.TrimSpace(toString(value))
		if stringValue == "" || IsEncryptedValue(stringValue) {
			result[key] = stringValue
			continue
		}
		encrypted, err := encryptString(stringValue)
		if err != nil {
			return nil, err
		}
		result[key] = encrypted
	}
	return result, nil
}

func decryptMapValues(configMap map[string]any, sensitiveKeys map[string]struct{}) (map[string]any, error) {
	result := make(map[string]any, len(configMap))
	for key, value := range configMap {
		result[key] = value
		if _, ok := sensitiveKeys[key]; !ok {
			continue
		}
		stringValue := toString(value)
		if stringValue == "" || !IsEncryptedValue(stringValue) {
			result[key] = stringValue
			continue
		}
		decrypted, err := decryptString(stringValue)
		if err != nil {
			return nil, err
		}
		result[key] = decrypted
	}
	return result, nil
}

func encryptString(plainText string) (string, error) {
	secret := getSecretKey()
	block, err := aes.NewCipher(secret)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	cipherText := gcm.Seal(nonce, nonce, []byte(plainText), nil)
	return encryptedPrefix + base64.StdEncoding.EncodeToString(cipherText), nil
}

// decodeCipherText 去掉 enc:v1: 前缀并做 base64 解码。
func decodeCipherText(cipherText string) ([]byte, error) {
	encoded := strings.TrimPrefix(strings.TrimSpace(cipherText), encryptedPrefix)
	return base64.StdEncoding.DecodeString(encoded)
}

// decryptRawWithKey 用单把派生密钥解开原始密文。
func decryptRawWithKey(raw, key []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("密文格式无效")
	}

	nonce, cipherBytes := raw[:nonceSize], raw[nonceSize:]
	plain, err := gcm.Open(nil, nonce, cipherBytes, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// decryptString 先用当前密钥解密；失败时依次尝试旧密钥（迁移/换钥过渡）。
func decryptString(cipherText string) (string, error) {
	raw, err := decodeCipherText(cipherText)
	if err != nil {
		return "", err
	}
	if plain, err := decryptRawWithKey(raw, getSecretKey()); err == nil {
		return plain, nil
	} else {
		for _, secret := range config.LegacyConfigSecrets() {
			sum := sha256.Sum256([]byte(secret))
			if plain, err := decryptRawWithKey(raw, sum[:]); err == nil {
				return plain, nil
			}
		}
		return "", err
	}
}

// decryptWithSecret 用任意指定密钥（原始字符串）解开 enc:v1 密文。
func decryptWithSecret(cipherText, secret string) (string, error) {
	raw, err := decodeCipherText(cipherText)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(secret)))
	return decryptRawWithKey(raw, sum[:])
}

// decryptUsingCurrentKey 只用当前密钥解密，用于判断某个密文是否已完成重加密。
func decryptUsingCurrentKey(cipherText string) (string, error) {
	return decryptWithSecret(cipherText, config.CurrentConfigSecret())
}

// decryptUsingLegacyKey 只用旧密钥解密（不含当前密钥），用于重加密判定。
func decryptUsingLegacyKey(cipherText string) (string, error) {
	raw, err := decodeCipherText(cipherText)
	if err != nil {
		return "", err
	}
	for _, secret := range config.LegacyConfigSecrets() {
		sum := sha256.Sum256([]byte(secret))
		if plain, err := decryptRawWithKey(raw, sum[:]); err == nil {
			return plain, nil
		}
	}
	return "", errors.New("没有可用的旧密钥")
}

func getSecretKey() []byte {
	secret := ""
	if config.App != nil {
		secret = strings.TrimSpace(config.App.ConfigSecret)
		if secret == "" {
			secret = strings.TrimSpace(config.App.SessionSecret)
		}
	}
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func toString(value any) string {
	switch val := value.(type) {
	case nil:
		return ""
	case string:
		return val
	case fmt.Stringer:
		return val.String()
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(val), 'f', -1, 32)
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case int32:
		return strconv.FormatInt(int64(val), 10)
	case uint64:
		return strconv.FormatUint(val, 10)
	case uint32:
		return strconv.FormatUint(uint64(val), 10)
	case bool:
		return strconv.FormatBool(val)
	default:
		return fmt.Sprintf("%v", val)
	}
}

func ConstantTimeEqual(a, b string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	macA := hmac.New(sha256.New, []byte("oneimg-constant-time"))
	macA.Write([]byte(a))
	macB := hmac.New(sha256.New, []byte("oneimg-constant-time"))
	macB.Write([]byte(b))
	return subtle.ConstantTimeCompare(macA.Sum(nil), macB.Sum(nil)) == 1
}
