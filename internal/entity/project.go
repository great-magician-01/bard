package entity

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	ProjectNovel = "novel"
	ProjectGame  = "game"
)

// ProjectSettings is the versioned JSON blob stored in projects.settings.
type ProjectSettings struct {
	DailyGoal           int    `json:"daily_goal"`
	ArtStyleAnchor      string `json:"art_style_anchor"`
	AIMonthlyTokenLimit int    `json:"ai_monthly_token_limit"`
	CountPunctuation    bool   `json:"count_punctuation"`
	ReviewProse         bool   `json:"review_prose"`
}

// DefaultSettings returns the settings a new project starts with.
func DefaultSettings() ProjectSettings {
	return ProjectSettings{
		DailyGoal:        2000,
		CountPunctuation: true,
		ReviewProse:      false,
	}
}

// Normalize fills zero values with safe defaults.
func (s ProjectSettings) Normalize() ProjectSettings {
	if s.DailyGoal <= 0 {
		s.DailyGoal = 2000
	}
	if s.AIMonthlyTokenLimit < 0 {
		s.AIMonthlyTokenLimit = 0
	}
	return s
}

// ParseSettings decodes projects.settings, falling back to defaults for
// missing keys.
func ParseSettings(raw []byte) ProjectSettings {
	s := DefaultSettings()
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &s)
	}
	return s.Normalize()
}

// Project is a writing project owned by one user.
type Project struct {
	ID        uuid.UUID
	OwnerID   uuid.UUID
	Name      string
	Kind      string
	Settings  ProjectSettings
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ProjectStats are the numbers shown on a project card.
type ProjectStats struct {
	Units        int `json:"units"` // chapters for novels, scenes for games
	WordCount    int `json:"word_count"`
	OpenFindings int `json:"open_findings"`
	TodayWords   int `json:"today_words"`
	DailyGoal    int `json:"daily_goal"`
	Endings      int `json:"endings"`
	RuleFindings int `json:"rule_findings"`
}

// ProjectListItem joins a project with its card statistics.
type ProjectListItem struct {
	Project
	Stats ProjectStats
}

// DocKindSpec describes one document kind for a project kind.
type DocKindSpec struct {
	Kind        string   `json:"kind"`
	Label       string   `json:"label"`
	Group       string   `json:"group"`
	Children    []string `json:"children"`
	AutoExtract bool     `json:"auto_extract"`
}

// FieldSpec is one attribute field of an entity kind.
type FieldSpec struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// EntityKindSpec describes one entity kind with its attribute fields.
type EntityKindSpec struct {
	Kind   string      `json:"kind"`
	Label  string      `json:"label"`
	Fields []FieldSpec `json:"fields"`
}

// ReviewItemSpec describes one review category.
type ReviewItemSpec struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// AssetTypeSpec describes one art asset type.
type AssetTypeSpec struct {
	Type  string `json:"type"`
	Label string `json:"label"`
}

// KindSpec drives the differences between novel and game projects.
type KindSpec struct {
	Kind        string           `json:"kind"`
	Label       string           `json:"label"`
	DocKinds    []DocKindSpec    `json:"doc_kinds"`
	EntityKinds []EntityKindSpec `json:"entity_kinds"`
	ReviewItems []ReviewItemSpec `json:"review_items"`
	AssetTypes  []AssetTypeSpec  `json:"asset_types"`
}

const (
	DocVolume    = "volume"
	DocChapter   = "chapter"
	DocOutline   = "outline"
	DocWorld     = "world"
	DocCharacter = "character"
	DocNumeric   = "numeric"
	DocPlot      = "plot"
	DocScene     = "scene"
	DocNote      = "note"

	GroupManuscript = "manuscript"
	GroupSettings   = "settings"
	GroupPlot       = "plot"
)

func f(key, label string) FieldSpec { return FieldSpec{Key: key, Label: label} }

func characterFields() []FieldSpec {
	return []FieldSpec{f("identity", "身份"), f("faction", "阵营"), f("age", "年龄"), f("appearance", "外貌"),
		f("personality", "性格"), f("speech_style", "说话风格"), f("motivation", "动机"), f("secret", "秘密"),
		f("abilities", "能力"), f("notes", "备注")}
}

func fieldsByKind() map[string][]FieldSpec {
	return map[string][]FieldSpec{
		"character": characterFields(),
		"location":  {f("region", "所属"), f("atmosphere", "氛围"), f("layout", "布局"), f("rules", "规则")},
		"faction":   {f("creed", "宗旨"), f("territory", "范围"), f("members", "成员"), f("relations", "他方关系")},
		"item":      {f("owner", "归属"), f("appearance", "外观"), f("effects", "效果"), f("limits", "限制")},
		"event":     {f("time", "时间"), f("place", "地点"), f("participants", "参与者"), f("outcome", "结果")},
		"rule":      {f("scope", "适用范围"), f("content", "内容"), f("exceptions", "例外")},
		"term":      {f("definition", "释义"), f("aka", "别称")},
		"skill":     {f("owner", "归属"), f("cost", "消耗"), f("cooldown", "冷却"), f("effects", "效果"), f("numbers", "数值引用")},
		"enemy":     {f("level", "等级"), f("stats", "属性"), f("skills", "技能"), f("drops", "掉落")},
		"quest":     {f("trigger", "触发"), f("goals", "目标"), f("rewards", "奖励"), f("scenes", "关联场景")},
		"variable":  {f("type", "类型"), f("default", "默认值"), f("description", "说明")},
	}
}

func entityKindSpecs(pairs [][2]string) []EntityKindSpec {
	fields := fieldsByKind()
	out := make([]EntityKindSpec, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, EntityKindSpec{Kind: p[0], Label: p[1], Fields: fields[p[0]]})
	}
	return out
}

var novelSpec = KindSpec{
	Kind:  ProjectNovel,
	Label: "小说",
	DocKinds: []DocKindSpec{
		{Kind: DocVolume, Label: "卷", Group: "structure", Children: []string{DocChapter}},
		{Kind: DocChapter, Label: "章", Group: GroupManuscript, AutoExtract: true},
		{Kind: DocOutline, Label: "大纲", Group: GroupSettings},
		{Kind: DocWorld, Label: "世界观", Group: GroupSettings},
		{Kind: DocCharacter, Label: "人物设定", Group: GroupSettings},
		{Kind: DocNote, Label: "备忘", Group: GroupSettings},
	},
	EntityKinds: entityKindSpecs([][2]string{
		{"character", "角色"}, {"location", "地点"}, {"faction", "势力"}, {"item", "物品"},
		{"event", "事件"}, {"rule", "规则"}, {"term", "术语"},
	}),
	ReviewItems: []ReviewItemSpec{
		{"continuity", "前后矛盾"}, {"ooc", "角色 OOC"}, {"foreshadow", "伏笔"},
		{"setting", "设定冲突"}, {"prose", "文笔节奏"},
	},
	AssetTypes: []AssetTypeSpec{{"portrait", "立绘"}, {"scene", "场景"}, {"prop", "道具"}},
}

var gameSpec = KindSpec{
	Kind:  ProjectGame,
	Label: "游戏脚本",
	DocKinds: []DocKindSpec{
		{Kind: DocPlot, Label: "剧情", Group: "structure", Children: []string{DocScene}},
		{Kind: DocScene, Label: "场景", Group: GroupPlot, AutoExtract: true},
		{Kind: DocOutline, Label: "大纲", Group: GroupSettings},
		{Kind: DocWorld, Label: "背景设定", Group: GroupSettings},
		{Kind: DocCharacter, Label: "角色设定", Group: GroupSettings},
		{Kind: DocNumeric, Label: "数值设定", Group: GroupSettings},
		{Kind: DocNote, Label: "备忘", Group: GroupSettings},
	},
	EntityKinds: entityKindSpecs([][2]string{
		{"character", "角色"}, {"location", "地点"}, {"faction", "势力"}, {"item", "物品"},
		{"skill", "技能"}, {"enemy", "敌人"}, {"quest", "任务"}, {"variable", "变量"},
		{"rule", "规则"}, {"term", "术语"}, {"event", "事件"},
	}),
	ReviewItems: []ReviewItemSpec{
		{"setting", "设定冲突"}, {"numeric", "数值一致性"}, {"branch", "剧情分支"},
		{"ooc", "角色 OOC"}, {"foreshadow", "伏笔"}, {"prose", "文笔节奏"},
	},
	AssetTypes: []AssetTypeSpec{{"portrait", "立绘"}, {"avatar", "头像"}, {"scene", "场景"},
		{"prop", "道具"}, {"cg", "CG"}, {"icon", "图标"}},
}

// SpecFor returns the project kind specification.
func SpecFor(kind string) (KindSpec, bool) {
	switch kind {
	case ProjectNovel:
		return novelSpec, true
	case ProjectGame:
		return gameSpec, true
	default:
		return KindSpec{}, false
	}
}

// DocKindAllowed reports whether the document kind is allowed in the project kind.
func DocKindAllowed(projectKind, docKind string) bool {
	spec, ok := SpecFor(projectKind)
	if !ok {
		return false
	}
	for _, d := range spec.DocKinds {
		if d.Kind == docKind {
			return true
		}
	}
	return false
}

// EntityKindAllowed reports whether the entity kind is allowed in the project kind.
func EntityKindAllowed(projectKind, entityKind string) bool {
	spec, ok := SpecFor(projectKind)
	if !ok {
		return false
	}
	for _, e := range spec.EntityKinds {
		if e.Kind == entityKind {
			return true
		}
	}
	return false
}

// DocKindInfo returns the spec for a document kind.
func DocKindInfo(projectKind, docKind string) (DocKindSpec, bool) {
	spec, ok := SpecFor(projectKind)
	if !ok {
		return DocKindSpec{}, false
	}
	for _, d := range spec.DocKinds {
		if d.Kind == docKind {
			return d, true
		}
	}
	return DocKindSpec{}, false
}

// AllowedParentKind returns the only document kind allowed as parent for a
// document kind, or "" when the kind must live at the root.
func AllowedParentKind(projectKind, docKind string) string {
	switch docKind {
	case DocChapter:
		if projectKind == ProjectNovel {
			return DocVolume
		}
	case DocScene:
		if projectKind == ProjectGame {
			return DocPlot
		}
	}
	return ""
}

// AutoExtract reports whether saving a document of this kind queues extraction.
func AutoExtract(projectKind, docKind string) bool {
	d, ok := DocKindInfo(projectKind, docKind)
	return ok && d.AutoExtract
}
