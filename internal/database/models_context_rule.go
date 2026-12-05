package database

// ContextRule guarda uma definição nativa, a ativação de uma revisão de plugin
// ou a desativação local de um arquivo do projeto, sempre na conta que decidiu.
type ContextRule struct {
	UUIDModel
	DisplayName  string   `gorm:"-" json:"displayName,omitempty"`
	SourceLabel  string   `gorm:"-" json:"sourceLabel,omitempty"`
	UserID       string   `gorm:"not null;uniqueIndex:context_rule_owner,priority:1" json:"-"`
	Origin       string   `gorm:"not null;uniqueIndex:context_rule_owner,priority:2" json:"origin"`
	Source       string   `gorm:"not null;uniqueIndex:context_rule_owner,priority:3" json:"source"`
	Name         string   `gorm:"not null;uniqueIndex:context_rule_owner,priority:4" json:"name"`
	Patterns     []string `gorm:"serializer:json" json:"patterns"`
	Instructions string   `json:"instructions"`
	Disabled     bool     `gorm:"not null" json:"disabled"`
	Digest       string   `json:"digest,omitempty"`
}
