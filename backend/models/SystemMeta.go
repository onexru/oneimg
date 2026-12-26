package models

// SystemMeta 保存系统级非敏感元数据（键值对），例如配置密钥指纹。
// 不要在这里存放密钥或可逆的敏感信息。
type SystemMeta struct {
	Key   string `gorm:"primaryKey;column:meta_key;size:64" json:"key"`
	Value string `gorm:"column:meta_value;type:text" json:"value"`
}

// TableName 指定表名（避免 GORM 自动复数）。
func (SystemMeta) TableName() string {
	return "system_meta"
}
