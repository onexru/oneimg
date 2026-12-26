package securestorage

import (
	"bytes"
	"testing"

	"oneimg/backend/config"
)

func TestDecryptFallsBackToLegacyKey(t *testing.T) {
	const oldSecret = "old-secret-0123456789abcdefghijklmnopqrstuvwxyz"
	const newSecret = "new-secret-abcdefghijklmnopqrstuvwxyz0123456789"

	config.App = &config.Config{ConfigSecret: oldSecret}
	encrypted, err := Encrypt([]byte("hello-image"))
	if err != nil {
		t.Fatalf("旧密钥加密失败: %v", err)
	}

	config.App = &config.Config{ConfigSecret: newSecret, ConfigSecretOld: []string{oldSecret}}
	got, err := Decrypt(encrypted)
	if err != nil || !bytes.Equal(got, []byte("hello-image")) {
		t.Fatalf("旧密钥兜底解密失败: got=%q err=%v", got, err)
	}

	// 新写入的数据用当前密钥，不需要旧密钥即可解开。
	fresh, err := Encrypt([]byte("new-image"))
	if err != nil {
		t.Fatalf("新密钥加密失败: %v", err)
	}
	config.App = &config.Config{ConfigSecret: newSecret}
	if got, err := Decrypt(fresh); err != nil || !bytes.Equal(got, []byte("new-image")) {
		t.Fatalf("新密文解密失败: got=%q err=%v", got, err)
	}
	if _, err := Decrypt(encrypted); err == nil {
		t.Fatal("缺少旧密钥时不应解开旧密文")
	}
}
