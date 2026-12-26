package config

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
)

const (
	persistentConfigSecretPath = "./data/.config_secret"
	// legacyConfigSecretPath 用于迁移/换钥过渡：把旧密钥逐行写进这个文件
	// （或设置 CONFIG_SECRET_OLD），启动时即可解开旧密文并自动用当前密钥重加密。
	legacyConfigSecretPath = "./data/.config_secret.old"
)

// CurrentConfigSecret 返回当前生效的配置加密密钥：
// CONFIG_SECRET 优先，否则使用 data/.config_secret（或会话密钥兜底）。
func CurrentConfigSecret() string {
	if App == nil {
		return ""
	}
	secret := strings.TrimSpace(App.ConfigSecret)
	if secret == "" {
		secret = strings.TrimSpace(App.SessionSecret)
	}
	return secret
}

// KeyFingerprintOf 返回密钥的短指纹（12 位十六进制）。
// 指纹不可逆，可安全地写入日志、数据库和界面，用来快速判断两处部署是否用了同一把密钥。
func KeyFingerprintOf(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("oneimg:config-key-fp:v1:" + secret))
	return hex.EncodeToString(sum[:6])
}

// CurrentKeyFingerprint 返回当前生效密钥的指纹。
func CurrentKeyFingerprint() string {
	return KeyFingerprintOf(CurrentConfigSecret())
}

// PersistedConfigSecret 读取 data/.config_secret 中的密钥（若存在且非空）。
// 不创建文件、不校验长度，只用于比对来源与启动自检回退。
func PersistedConfigSecret() (string, bool) {
	data, err := os.ReadFile(persistentConfigSecretPath)
	if err != nil {
		return "", false
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", false
	}
	return secret, true
}

// AdoptPersistedConfigSecret 把当前生效密钥切换为 data/.config_secret 中的密钥。
// 仅在「当前密钥（来自环境变量或 .env）打不开数据库，而该文件里的密钥可以」时
// 由启动自检调用；原密钥会被加入旧密钥列表，保证此前由它加密的内容仍可读取与
// 重加密。返回原密钥与采纳后密钥的指纹，便于日志提示。
func AdoptPersistedConfigSecret() (oldFingerprint, newFingerprint string, ok bool) {
	if App == nil {
		return "", "", false
	}
	persisted, exists := PersistedConfigSecret()
	if !exists {
		return "", "", false
	}
	old := CurrentConfigSecret()
	if persisted == old {
		return "", "", false
	}
	oldSource := strings.TrimSpace(App.ConfigSecretSource)
	if oldSource == "" {
		oldSource = "未知来源"
	}
	App.ConfigSecret = persisted
	App.ConfigSecretSource = persistentConfigSecretPath + "（自动回退，原值来自 " + oldSource + "）"
	if old != "" {
		App.ConfigSecretOld = append([]string{old}, App.ConfigSecretOld...)
	}
	return KeyFingerprintOf(old), KeyFingerprintOf(persisted), true
}

// LegacyConfigSecrets 返回与当前密钥不同的旧密钥列表。
func LegacyConfigSecrets() []string {
	if App == nil {
		return nil
	}
	current := CurrentConfigSecret()
	out := make([]string, 0, len(App.ConfigSecretOld))
	for _, secret := range App.ConfigSecretOld {
		secret = strings.TrimSpace(secret)
		if secret != "" && secret != current {
			out = append(out, secret)
		}
	}
	return out
}

// HasLegacyConfigSecrets 表示是否配置了旧密钥（用于自动重加密与读取历史加密文件）。
func HasLegacyConfigSecrets() bool {
	return len(LegacyConfigSecrets()) > 0
}

// ConfigSecretResetRequested 表示管理员确认放弃旧密钥数据、强制用新密钥启动。
func ConfigSecretResetRequested() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CONFIG_SECRET_RESET"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// loadLegacyConfigSecrets 从 CONFIG_SECRET_OLD（逗号/换行分隔）与
// data/.config_secret.old（每行一个）收集旧密钥。两者可同时使用。
func loadLegacyConfigSecrets() []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(secret string) {
		secret = strings.TrimSpace(secret)
		if secret == "" {
			return
		}
		if _, ok := seen[secret]; ok {
			return
		}
		seen[secret] = struct{}{}
		out = append(out, secret)
	}

	raw := os.Getenv("CONFIG_SECRET_OLD")
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	}) {
		add(part)
	}
	if data, err := os.ReadFile(legacyConfigSecretPath); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			add(strings.TrimPrefix(line, "\ufeff"))
		}
	}
	return out
}
