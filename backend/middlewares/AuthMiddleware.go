package middlewares

import (
 "net/http"
 "strings"
 "time"
 "oneimg/backend/database"
 "oneimg/backend/models"
 "oneimg/backend/utils/authsecurity"
 "oneimg/backend/utils/settings"
 "github.com/gin-contrib/sessions"
 "github.com/gin-gonic/gin"
 "gorm.io/gorm"
)

type AuthResponse struct { Code int `json:"code"`; Message string `json:"message"` }
func rejectAuth(c *gin.Context,status int,message string) { c.AbortWithStatusJSON(status,AuthResponse{Code:status,Message:message}) }
func setCurrentUser(c *gin.Context,u *models.User) {
 c.Set("user_id",u.ID); c.Set("user_role",u.Role); c.Set("username",u.Username); c.Set("current_user",u)
}

// Explicit Authorization is authoritative, including when API access is off.
// An invalid credential MUST NOT silently fall back to an authenticated cookie.
func AuthMiddleware() gin.HandlerFunc { return authenticate(false) }
func OptionalAuthMiddleware() gin.HandlerFunc { return authenticate(true) }
func authenticate(optional bool) gin.HandlerFunc {
 return authenticateDB(optional,func() *gorm.DB { db:=database.GetDB(); if db==nil{return nil};return db.DB },settings.GetSettings)
}
// Dependencies are injectable for isolated SQLite/httptest regressions without
// mutating the production database singleton or global settings cache.
func authenticateDB(optional bool, getDB func() *gorm.DB, getSettings func()(models.Settings,error)) gin.HandlerFunc {
 return func(c *gin.Context) {
  db:=getDB()
  if db==nil { rejectAuth(c,503,"认证服务暂不可用"); return }
  if headers,present:=c.Request.Header["Authorization"]; present {
   if len(headers)!=1 { rejectAuth(c,401,"API 凭据无效"); return }
   raw,ok:=parseAPIToken(headers[0]); if !ok { rejectAuth(c,401,"API 凭据无效"); return }
   setting,err:=getSettings(); if err!=nil { rejectAuth(c,503,"认证配置暂不可用"); return }
   token,err:=authsecurity.ValidateAPICredential(db,setting,raw)
   if err!=nil { rejectAuth(c,401,"API 凭据无效、已过期或 API 未开启"); return }
   scope:=tokenRouteScope(c.Request.Method,c.Request.URL.Path)
   if scope=="" || !authsecurity.HasScope(token,scope) { rejectAuth(c,403,"API 凭据无此操作权限"); return }
   var user models.User
   if db.First(&user,token.OwnerID).Error!=nil { rejectAuth(c,401,"API 凭据所属用户不存在"); return }
   // Controllers still enforce image ownership/bucket permissions. Tokens never
   // gain the superadmin permission bypass or settings/user/storage endpoints.
   // 权限码由 token 自己的 scopes 推导，不再写死：写死时无论 token 实际持有什么
   // scope，控制器侧都只认 image:read / upload:write，删除等操作永远过不去。
   user.Password=""; user.Role=models.RoleUser; user.Permission.Codes=authsecurity.PermissionCodes(token.Scopes)
   setCurrentUser(c,&user); c.Set("auth_method","api_token"); c.Set("api_credential",token)
   c.Next(); return
  }
  session:=sessions.Default(c)
  if session.Get("logged_in")!=true {
   if optional { c.Next(); return }; rejectAuth(c,401,"用户未登录或会话已过期"); return
  }
  id,ok:=session.Get("user_id").(int); if !ok || id==0 { rejectAuth(c,401,"会话信息无效"); return }
  var user models.User
  if id<0 {
   setting,err:=getSettings(); if err!=nil { rejectAuth(c,503,"认证配置暂不可用"); return }
   if !setting.Tourist { rejectAuth(c,401,"游客访问未开启"); return }
   credential,_:=c.Cookie(authsecurity.GuestCookie)
   var guest models.GuestIdentity
   if len(credential)!=43 || db.Where("id = ? AND credential_hash = ? AND expires_at > ?",-id,authsecurity.Digest(credential),time.Now()).First(&guest).Error!=nil {
    rejectAuth(c,401,"游客恢复凭据已失效，请重新进入游客模式"); return
   }
   user=models.User{ID:-guest.ID,Role:models.RoleGuest,Username:guest.OwnerKey}
   c.Set("guest_identity_verified",true)
   // OwnerKey is public. The durable HttpOnly bearer never enters context/JSON.
   c.Set("guest_owner_key",guest.OwnerKey)
  } else {
   if err:=db.First(&user,id).Error; err!=nil { rejectAuth(c,401,"用户不存在或已被禁用"); return }
   version,ok:=session.Get("auth_version").(uint64)
   if !ok || version!=user.AuthVersion { rejectAuth(c,401,"会话已撤销，请重新登录"); return }
  }
  user.Password=""; setCurrentUser(c,&user); c.Set("auth_method","session"); c.Next()
 }
}
func parseAPIToken(header string) (string,bool) {
 // Preserve legacy header syntax and support standard Bearer without accepting
 // duplicate/comma-combined headers or empty/oversized credentials.
 var raw string
 if strings.HasPrefix(header,"oneimg_token=") { raw=strings.TrimPrefix(header,"oneimg_token=")
 } else if strings.HasPrefix(header,"Bearer ") { raw=strings.TrimPrefix(header,"Bearer ") } else { return "",false }
 if raw=="" || len(raw)>256 || strings.ContainsAny(raw," ,\t\r\n") { return "",false }; return raw,true
}
// imageIDPath 判断 path 是否形如 /api/images/<数字>。
// 不能只判前缀：/api/images/tag、/api/images/tags 是删标签的入口，
// 归 image:tag:delete 管，用 image:delete 的 token 不该顺手把标签也删掉。
func imageIDPath(path string) bool {
 return prefixedImageIDPath("/api/images/",path)
}
func prefixedImageIDPath(prefix,path string) bool {
 rest:=strings.TrimPrefix(path,prefix)
 if rest==path || rest=="" { return false }
 for _,r:=range rest { if r<'0' || r>'9' { return false } }
 return true
}
func tokenRouteScope(method,path string) string {
 if method==http.MethodGet {
  switch path { case "/api/user/status","/api/uploadConfig","/api/buckets/list","/api/tags","/api/images":return "image:read" }
  if strings.HasPrefix(path,"/api/images/") && !strings.Contains(strings.TrimPrefix(path,"/api/images/"),"/") { return "image:read" }
 }
 if method==http.MethodPost {
  switch path {
   case "/api/upload","/api/upload/images","/api/images/upload","/api/images/url":return "upload:write"
   // PicGo 兼容接口（Lsky Pro v2 风格）复用上传权限。
   case "/api/v1/upload":return "upload:write"
   // 批量删除走 POST（反代会丢 DELETE 的 body），scope 与单张删除一致。
   case "/api/images/batch-delete":return "image:delete"
  }
 }
 // /api/v1/images/:id 是 lankong 插件 Sync Delete 调用的删除接口。
 if method==http.MethodDelete && (imageIDPath(path) || prefixedImageIDPath("/api/v1/images/",path)) { return "image:delete" }
 return ""
}
func RequirePermission(required string) gin.HandlerFunc {
 return func(c *gin.Context) {
  u,ok:=GetCurrentUser(c); if !ok { rejectAuth(c,401,"用户信息获取失败"); return }
  if c.GetString("auth_method")=="api_token" {
   if !u.Permission.HasPermission(required) { rejectAuth(c,403,"API 凭据无此操作权限"); return }
  } else if u.ID==models.SuperAdminID || u.Permission.HasPermission("*") { c.Next(); return
  } else if !u.Permission.HasPermission(required) { rejectAuth(c,403,"无操作权限，需要权限: ["+models.GetPermissionName(required)+"]"); return }
  c.Next()
 }
}
func AdminOnlyMiddleware() gin.HandlerFunc {
 return func(c *gin.Context) { if c.GetString("auth_method")=="api_token" || c.GetInt("user_role")!=models.RoleAdmin { rejectAuth(c,403,"无权访问"); return }; c.Next() }
}

// RequireSettingPermission 要求超管，或持有任一 setting:* 权限码。
//
// 用于「系统级策略」类操作（如账号默认/单个配额）：这些操作不属于用户管理
// 的权限码体系，而是与设置项同源。若直接挂 RequirePermission("setting:list")
// 会过窄（只持 setting:upload 的人改不了上传配额，而那正是他的本职），
// 若挂 AdminOnly 又会让委派者完全无法操作。
func RequireSettingPermission() gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := GetCurrentUser(c)
		if !ok {
			rejectAuth(c, 401, "用户信息获取失败")
			return
		}
		if c.GetString("auth_method") == "api_token" {
			rejectAuth(c, 403, "API 凭据无此操作权限")
			return
		}
		if u.ID == models.SuperAdminID || u.Permission.HasPermission("*") {
			c.Next()
			return
		}
		for _, code := range u.Permission.Codes {
			if strings.HasPrefix(code, "setting:") {
				c.Next()
				return
			}
		}
		rejectAuth(c, 403, "无操作权限，需要任一系统设置权限")
	}
}

// RequireAnyPermission 要求持有任一给定权限码（OR 语义）。用于同一端点
// 服务多个管理流程的场景（如存储连接测试同时服务创建与编辑表单）。
// API token 凭据一律拒绝：token scope 白名单不含管理端点。
func RequireAnyPermission(required ...string) gin.HandlerFunc {
 return func(c *gin.Context) {
  u,ok:=GetCurrentUser(c); if !ok { rejectAuth(c,401,"用户信息获取失败"); return }
  if c.GetString("auth_method")=="api_token" { rejectAuth(c,403,"API 凭据无此操作权限"); return }
  allowed := u.ID==models.SuperAdminID || u.Permission.HasPermission("*")
  if !allowed {
   for _, code := range required {
    if u.Permission.HasPermission(code) { allowed = true; break }
   }
  }
  if !allowed {
   names := make([]string, 0, len(required))
   for _, code := range required { names = append(names, models.GetPermissionName(code)) }
   rejectAuth(c,403,"无操作权限，需要权限: ["+strings.Join(names," / ")+"]"); return
  }
  c.Next()
 }
}
func GetCurrentUser(c *gin.Context) (*models.User,bool) { v,ok:=c.Get("current_user"); if !ok { return nil,false }; u,ok:=v.(*models.User); return u,ok && u!=nil }
