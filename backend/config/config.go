package config

import (
	"crypto/rand"
	"encoding/base64"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	// 服务器配置
	Port string
	// AppURL 是对外唯一地址：生成图片链接、Cookie Secure 判定、外部登录回调都基于它。
	AppURL string
	// AppURLs 是允许访问本实例的全部地址（含 AppURL）。同一个实例挂多个域名时
	// （新老域名并存、内网名、CDN 回源域名），同源校验与 CORS 认这一整个列表，
	// 而对外链接仍只产出 AppURL 一个，避免同一张图在不同域名下给出不同地址。
	AppURLs []string

	// Sqlite3数据库
	SqlitePath string

	// 数据库配置
	DbType            string
	DbHost            string
	DbPort            int
	DbUser            string
	DbPassword        string
	DbName            string
	DbCaCertPath      string
	DbSkipCertVerify  bool
	DbTLSMode         string
	DbTLSServerName   string
	DbMaxOpenConns    int
	DbMaxIdleConns    int
	DbConnMaxLifetime time.Duration
	DbConnMaxIdleTime time.Duration

	// 上传文件配置
	UploadRoot   string
	MaxFileSize  int64
	AllowedTypes []string

	// 默认用户
	DefaultUser string
	DefaultPass string

	// JWT配置
	JWTSecret string

	// Session配置
	SessionSecret string

	// 配置加密
	ConfigSecret string
	// ConfigSecretSource 记录当前生效的 CONFIG_SECRET 来自哪里（进程环境变量 /
	// .env / data/.config_secret），用于启动日志与密钥不匹配时的诊断提示。
	ConfigSecretSource string
	// ConfigSecretOld 是迁移/换钥过渡期保留的旧密钥：只用于解密，加密始终用 ConfigSecret。
	// 来自 CONFIG_SECRET_OLD 或 data/.config_secret.old，启动后会自动把数据库密文重加密为当前密钥。
	ConfigSecretOld []string

	// 反向代理信任列表（IP/CIDR）。
	//
	// 语义是「安全默认」：留空 = 不信任任何代理，客户端 IP 一律取 TCP 连接的对端
	// 地址，任何 X-Forwarded-For / X-Real-IP 都被忽略。只有把反代的出口地址
	// 显式列进来，才会采信这些头。
	//
	// 反代部署时list为空会导致所有访客被当成同一个 IP（反代自己），
	// 30 次/分钟的全站预算被共享 —— 一个访客刷满，全站都登不进来。
	// 详见 routes.trustedProxies。
	TrustedProxies []string

	// 演示模式（DEMO_MODE=1 时启用）：全站只读——
	// 禁止上传图片 / 禁止一切写操作（增删改），仅保留登录、浏览与查询。
	// 由演示版镜像的 entrypoint / Dockerfile.demo 注入，普通部署不受影响。
	DemoMode bool
}

// 全局配置实例
var App *Config

// 检查.env文件/目录状态
func EnvExists() bool {
	info, err := os.Stat(".env")
	if os.IsNotExist(err) {
		return false
	}
	// 如果存在但不是文件，先删除目录
	if err == nil && info.IsDir() {
		log.Printf("发现.env是目录，正在删除...")
		if err := os.RemoveAll(".env"); err != nil {
			log.Fatalf("删除.env目录失败：%v", err)
		}
		return false
	}
	return true
}

// 创建默认.env文件
func CreateDefaultEnv() {
	// 创建data目录（避免SQLite路径报错）
	if err := os.MkdirAll("./data", 0755); err != nil {
		log.Fatalf("创建data目录失败：%v", err)
	}

	// 注意：这里不再把随机 SESSION_SECRET 写进 .env。容器部署中 .env 位于镜像层
	// 而非 ./data 卷，重建容器后该值会丢失并要求重新生成；会话密钥统一由
	// loadOrCreatePersistentSessionSecret() 持久化到 data/.session_secret。

	// 直接定义.env模板内容
	envTemplate := `# 服务器配置
SERVER_PORT=8080
APP_URL=http://localhost:8080
# 同一个实例需要多个访问域名时（新老域名并存、内网名、CDN 回源域名），
# 在这里用逗号分隔列出。第一项作为对外主地址（图片链接、Cookie Secure、
# 外部登录回调都基于它），其余项只用于放行同源写请求与 CORS。
# 留空表示只信任 APP_URL。
# APP_URLS=https://img.example.com,https://old-img.example.com
APP_URLS=

# 数据库配置
DB_TYPE=sqlite
# 类型可选：sqlite | mysql | postgres
SQLITE_PATH=./data/data.db
DB_HOST=localhost
DB_PORT=3306
DB_USER=root
DB_PASSWORD=
DB_NAME=oneimg
# TLS 模式：auto | disable | preferred | required | verify-ca | verify-full
# auto（默认）：DB_HOST 为本机/私有地址时 preferred，公网地址时 verify-full
DB_TLS_MODE=auto
# 校验证书时使用的主机名，留空等于 DB_HOST
DB_TLS_SERVER_NAME=
# CA证书路径（仅 verify-ca / verify-full 使用）。省略时使用系统 CA；路径错误会拒绝启动。
DB_CA_CERT_PATH=./ca/isrgrootx1.pem
# 旧配置兼容：DB_TLS_MODE 未设置或为 auto 时，true 等价于 DB_TLS_MODE=required
DB_SKIP_CERT_VERIFY=false
DB_MAX_OPEN_CONNS=10
DB_MAX_IDLE_CONNS=2
DB_CONN_MAX_LIFETIME=30m
DB_CONN_MAX_IDLE_TIME=5m

# 文件上传配置
UPLOAD_ROOT=./uploads
MAX_FILE_SIZE=10485760
ALLOWED_TYPES=image/jpeg,image/png,image/gif,image/webp

# 默认用户配置
DEFAULT_USER=admin
# 留空时仅在首次创建管理员时生成强密码，保存于 data/.initial_admin_password（0600）；不在日志输出
DEFAULT_PASS=

# Session配置
# 留空时自动生成并持久化到 data/.session_secret（随 ./data 卷保留，重建容器/重启进程都不会变）。
# 显式配置时必须 >= 32 字符，否则启动失败。
SESSION_SECRET=

# 配置加密密钥（用于敏感配置及图片文件加密，启用加密存储后请勿更换）
# 留空时自动生成并持久化到 data/.config_secret（同样随 ./data 卷保留），迁移时请一并带走该文件。
# 如只有旧实例的密钥、想过渡到新密钥：把旧密钥写进 data/.config_secret.old（每行一个）
# 或设置 CONFIG_SECRET_OLD=旧密钥，重启后会自动把数据库中的密文重加密为当前密钥。
# 确认旧密钥已丢失、愿放弃旧的加密数据时，可设 CONFIG_SECRET_RESET=1 启动一次（存储凭据需重填）。
CONFIG_SECRET=
`

	// 密钥类自动生成值一律留空，由 loadOrCreatePersistent*() 统一管理并落到
	// ./data 卷（data/.session_secret、data/.config_secret），避免把密钥写进镜像层。
	envContent := envTemplate

	// 写入.env文件
	wd, err := os.Getwd()
	if err != nil {
		log.Fatalf("获取当前工作目录失败：%v", err)
	}
	envPath := filepath.Join(wd, ".env")

	// 确保目标路径不是目录
	if info, err := os.Stat(envPath); err == nil && info.IsDir() {
		log.Fatalf("无法写入.env文件：%s 是一个目录", envPath)
	}

	if err := os.WriteFile(envPath, []byte(envContent), 0600); err != nil {
		log.Fatalf("生成默认.env文件失败：%v", err)
	}

	log.Printf("✅ 首次启动：自动生成.env文件（路径：%s）", envPath)
}

// 生成指定长度的随机密钥（base64编码）
func generateRandomSecret(length int) string {
	bytes := make([]byte, length)
	_, err := rand.Read(bytes)
	if err != nil {
		log.Fatalf("生成随机密钥失败：%v", err)
	}
	return base64.URLEncoding.EncodeToString(bytes)
}

// loadOrCreatePersistentConfigSecret keeps the image-encryption key in the
// data directory. This matters for container deployments where /app/data is
// persistent but a generated /app/.env disappears when the container is
// recreated.
func loadOrCreatePersistentConfigSecret() string {
	const secretPath = persistentConfigSecretPath
	if stored, err := os.ReadFile(secretPath); err == nil {
		if secret := strings.TrimSpace(string(stored)); secret != "" {
			if err := os.Chmod(secretPath, 0600); err != nil {
				log.Fatalf("保护配置密钥权限失败: %v", err)
			}
			return secret
		}
		log.Fatal("持久化配置密钥文件为空，拒绝生成替代密钥")
	} else if !os.IsNotExist(err) {
		log.Fatalf("读取持久化配置密钥失败（拒绝替换现有密钥）: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(secretPath), 0755); err != nil {
		log.Fatalf("创建配置密钥目录失败：%v", err)
	}
	secret := generateRandomSecret(32)
	if err := os.WriteFile(secretPath, []byte(secret+"\n"), 0600); err != nil {
		log.Fatalf("保存持久化配置密钥失败：%v", err)
	}
	return secret
}

// loadOrCreatePersistentSessionSecret keeps the session-signing key in the data
// directory, mirroring loadOrCreatePersistentConfigSecret. Without this, an
// empty SESSION_SECRET regenerated on every start (and every container
// recreation, since /app/.env lives in the image layer rather than ./data),
// logging out every user and invalidating in-flight OIDC/CAS state cookies.
func loadOrCreatePersistentSessionSecret() string {
	const secretPath = "./data/.session_secret"
	if stored, err := os.ReadFile(secretPath); err == nil {
		if secret := strings.TrimSpace(string(stored)); secret != "" {
			if err := os.Chmod(secretPath, 0600); err != nil {
				log.Fatalf("保护会话密钥权限失败: %v", err)
			}
			if len(secret) < 32 {
				log.Fatal("持久化会话密钥长度不足 32 字符，拒绝启动（请删除 data/.session_secret 后重启以重新生成，这将使现有登录状态失效）")
			}
			return secret
		}
		log.Fatal("持久化会话密钥文件为空，拒绝生成替代密钥")
	} else if !os.IsNotExist(err) {
		log.Fatalf("读取持久化会话密钥失败（拒绝替换现有密钥）: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(secretPath), 0755); err != nil {
		log.Fatalf("创建会话密钥目录失败：%v", err)
	}
	secret := generateRandomSecret(32)
	if err := os.WriteFile(secretPath, []byte(secret+"\n"), 0600); err != nil {
		log.Fatalf("保存持久化会话密钥失败：%v", err)
	}
	return secret
}

// 初始化配置（优先加载外部.env，无则生成默认）
func NewConfig() {
	// 1. 检查.env文件，不存在则生成
	if !EnvExists() {
		CreateDefaultEnv()
	}

	// 记录加载 .env 之前进程环境里是否已有 CONFIG_SECRET（godotenv 不会覆盖它），
	// 用来区分「环境变量」和「.env 文件」两种来源，排查密钥冲突时很有用。
	configSecretFromProcessEnv := strings.TrimSpace(os.Getenv("CONFIG_SECRET"))

	// 2. 加载.env文件（此时必存在）
	err := godotenv.Load()
	if err != nil {
		log.Fatalf("加载.env文件失败：%v", err)
	}

	// 3. 解析配置项
	maxFileSize, _ := strconv.ParseInt(getEnv("MAX_FILE_SIZE", "10485760"), 10, 64)
	allowedTypes := strings.Split(getEnv("ALLOWED_TYPES", "image/jpeg,image/png,image/gif,image/webp"), ",")
	port := getEnv("SERVER_PORT", getEnv("PORT", "8080"))
	appURL := getEnv("APP_URL", "http://localhost:"+port)
	// APP_URLS 用于「一个实例多个域名」的场景（新老域名并存、内网名、CDN 回源）。
	// 配了它就以**第一项作为主地址**，APP_URL 退居白名单末尾（仍按显式配置生效），
	// 这样老部署只配 APP_URL 时行为完全不变。
	appURLs := parseAppURLs(getEnv("APP_URLS", ""), appURL)
	if len(appURLs) > 0 {
		appURL = appURLs[0]
	}

	// Sqlite3配置
	sqlitePath := getEnv("SQLITE_PATH", "./data/data.db")
	// 确保SQLite目录存在
	if err := os.MkdirAll(filepath.Dir(sqlitePath), 0755); err != nil {
		log.Printf("警告：创建SQLite目录失败：%v", err)
	}

	// Mysql配置
	dbType := getEnv("DB_TYPE", "sqlite3")
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort, _ := strconv.Atoi(getEnv("DB_PORT", "3306"))
	dbUser := getEnv("DB_USER", "root")
	dbPassword := getEnv("DB_PASSWORD", "")
	dbName := getEnv("DB_NAME", "oneimg")
	dbCaCertPath := getEnv("DB_CA_CERT_PATH", "")
	dbSkipCertVerify := getEnv("DB_SKIP_CERT_VERIFY", "false") == "true"
	dbTLSMode := normalizeTLSMode(getEnv("DB_TLS_MODE", ""))
	dbTLSServerName := strings.TrimSpace(getEnv("DB_TLS_SERVER_NAME", ""))

	// 默认用户配置
	defaultUser := getEnv("DEFAULT_USER", "admin")
	defaultPass := getEnv("DEFAULT_PASS", "")

	// JWT配置（默认生成随机密钥，避免硬编码）
	jwtSecret := getEnv("JWT_SECRET", generateRandomSecret(32))

	// Session配置（读取.env中的值，无则持久化到 data/.session_secret）
	//
	// 注意：docker-compose.yml 注入 SESSION_SECRET=${SESSION_SECRET:-}，未配置时
	// 进程环境里存在一个空值变量；godotenv 不会覆盖已存在（即使为空）的变量，
	// 所以这里必须把空值当作“未设置”处理，否则每次重启都会换新密钥。
	sessionSecret := strings.TrimSpace(os.Getenv("SESSION_SECRET"))
	if sessionSecret == "" {
		sessionSecret = loadOrCreatePersistentSessionSecret()
	} else if len(sessionSecret) < 32 {
		log.Fatal("SESSION_SECRET must contain at least 32 characters (leave it empty to auto-generate a persistent strong secret)")
	}
	configSecret := strings.TrimSpace(getEnv("CONFIG_SECRET", ""))
	configSecretSource := ""
	if configSecret == "" {
		configSecret = loadOrCreatePersistentConfigSecret()
		configSecretSource = persistentConfigSecretPath
	} else if len(configSecret) < 32 {
		// 与 SESSION_SECRET 的强制检查保持一致的 fail-closed 行为：
		// CONFIG_SECRET 直接派生数据库敏感凭证的 AES 密钥，弱口令会使
		// 全部存储凭证在数据库泄露后被离线暴力破解。
		log.Fatal("CONFIG_SECRET must contain at least 32 characters (leave it empty to auto-generate a strong random secret)")
	} else if configSecretFromProcessEnv != "" {
		configSecretSource = "环境变量 CONFIG_SECRET"
	} else {
		configSecretSource = ".env 文件中的 CONFIG_SECRET"
	}
	configSecretOld := loadLegacyConfigSecrets()

	// 初始化全局配置
	App = &Config{
		Port:               port,
		AppURL:             appURL,
		AppURLs:            appURLs,
		SqlitePath:         sqlitePath,
		DbType:             dbType,
		DbHost:             dbHost,
		DbPort:             dbPort,
		DbUser:             dbUser,
		DbPassword:         dbPassword,
		DbName:             dbName,
		MaxFileSize:        maxFileSize,
		AllowedTypes:       allowedTypes,
		DefaultUser:        defaultUser,
		DefaultPass:        defaultPass,
		JWTSecret:          jwtSecret,
		SessionSecret:      sessionSecret,
		ConfigSecret:       configSecret,
		ConfigSecretSource: configSecretSource,
		ConfigSecretOld:    configSecretOld,
		DbCaCertPath:       dbCaCertPath,
		DbSkipCertVerify:   dbSkipCertVerify,
		DbTLSMode:          dbTLSMode,
		DbTLSServerName:    dbTLSServerName,
		DbMaxOpenConns:     positiveEnvInt("DB_MAX_OPEN_CONNS", 10),
		DbMaxIdleConns:     nonnegativeEnvInt("DB_MAX_IDLE_CONNS", 2),
		DbConnMaxLifetime:  positiveEnvDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute),
		DbConnMaxIdleTime:  positiveEnvDuration("DB_CONN_MAX_IDLE_TIME", 5*time.Minute),
		UploadRoot:         getEnv("UPLOAD_ROOT", "./uploads"),
		TrustedProxies:     parseTrustedProxies(getEnv("TRUSTED_PROXIES", "")),
		DemoMode:           getEnv("DEMO_MODE", "") == "1" || strings.EqualFold(getEnv("DEMO_MODE", ""), "true"),
	}

	log.Printf("🔐 配置密钥指纹: %s（来源：%s；迁移实例时请一并带走 data/.config_secret 或原 CONFIG_SECRET）", KeyFingerprintOf(configSecret), configSecretSource)
	if persisted, ok := PersistedConfigSecret(); ok && persisted != configSecret {
		log.Printf("⚠️ 检测到两把不同的配置密钥：%s（指纹 %s）与 %s（指纹 %s）。当前优先使用前者；若数据库由后者加密，启动自检会自动回退到 data/.config_secret 并提示清理重复配置",
			configSecretSource, KeyFingerprintOf(configSecret), persistentConfigSecretPath, KeyFingerprintOf(persisted))
	}
	if len(configSecretOld) > 0 {
		log.Printf("🔑 已加载 %d 个旧配置密钥（CONFIG_SECRET_OLD / data/.config_secret.old），用于解密历史密文", len(configSecretOld))
	}
	if App.DemoMode {
		log.Println("🖥️ 演示模式已启用：全站只读，禁止上传与一切修改操作")
	}
	if len(App.AppURLs) > 1 {
		log.Printf("🌐 多域名已启用：对外主地址 %s；可信来源 %d 个（%s）",
			App.AppURL, len(App.AppURLs), strings.Join(App.AppURLs, "、"))
	}
	// 本机部署把信任范围说清楚：只认配置里的域名，端口不参与比较，
	// 所以前端换端口联调（vite 3000 → 后端 8080）不需要改配置；
	// 换域名 / 加域名才要写进 APP_URLS。
	if len(App.AppURLs) == 1 && isLoopbackOrigin(App.AppURLs[0]) {
		log.Printf("🔧 本机部署：CORS 与写请求只信任域名 %s（localhost / 127.0.0.1 / [::1] 等价，端口不限）；换新域名请加进 APP_URLS", App.AppURLs[0])
	}
	log.Println("✅ 配置初始化完成")
}

// parseTrustedProxies 解析 TRUSTED_PROXIES（逗号分隔的 IP / CIDR）。
//
// 安全默认：**任何无法确认是合法 IP 或 CIDR 的条目都会拒绝启动**，而不是
// 悄悄跳过 —— 否则写错一个字符，应用会以「不信任任何代理」的姿态启动，
// 表面上一切正常，实际所有访客共用一个 IP 预算，反代部署下 30 次/分钟是
// 全站共享（一个访客刷满就全站登录 429）。
//
// 空值/纯空白返回 nil，表示不信任任何代理（直连部署的正确配置）。
func parseTrustedProxies(raw string) []string {
	var out []string
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if !proxyEntryValid(entry) {
			log.Fatalf("TRUSTED_PROXIES 条目无效: %q（应为 IP 或 CIDR，多个用英文逗号分隔）", entry)
		}
		out = append(out, entry)
	}
	return out
}

// proxyEntryValid 判断单个条目是否是合法的 IP 或 CIDR。
// 抽成独立函数是为了让测试能直接断言判据，而不必杀进程验证 log.Fatalf。
func proxyEntryValid(entry string) bool {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return false
	}
	if net.ParseIP(entry) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(entry)
	return err == nil
}

// normalizeTLSMode 规范化 DB_TLS_MODE，接受 libpq 风格别名；未知取值拒绝启动。
// 返回空字符串表示未设置。
func normalizeTLSMode(raw string) string {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "", "auto", "disable", "preferred", "required", "verify-ca", "verify-full":
		return mode
	case "disabled":
		return "disable"
	case "prefer":
		return "preferred"
	case "require":
		return "required"
	}
	log.Fatalf("DB_TLS_MODE 取值无效: %q（可选 auto | disable | preferred | required | verify-ca | verify-full）", raw)
	return ""
}

// 获取环境变量
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
