package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

var assistKindLabels = map[string]string{
	"continue": "续写（生成 2–4 段正文，直接接在上下文之后）",
	"polish":   "润色（只改表达不改情节）",
	"expand":   "扩写（补充细节与描写）",
	"shorten":  "缩写（压缩表达，保留信息）",
	"voice":    "改口吻（按指定角色的说话风格改写）",
	"dialogue": "转对话（把叙述或内容改写成角色对话）",
	"rewrite":  "改写（按用户指令重写）",
	"free":     "自由指令（按用户要求生成或修改文本）",
}

// AssistRequest is an inline assistance request.
type AssistRequest struct {
	UserID        uuid.UUID
	DocumentID    uuid.UUID
	BaseRev       int
	Kind          string
	BlockID       string
	Selection     string
	Instruction   string
	VoiceEntityID string
}

// AssistResult is returned after the stream completes and the suggestion is stored.
type AssistResult struct {
	SuggestionID uuid.UUID
	Generated    string
	Model        string
	TokensIn     int
	TokensOut    int
}

// Assist streams a model completion and records the result in ai_suggestions.
func (s *Service) Assist(ctx context.Context, req AssistRequest, emit func(delta string) error) (*AssistResult, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	kindLabel, ok := assistKindLabels[kind]
	if !ok {
		kind = "free"
		kindLabel = assistKindLabels[kind]
	}
	meter := s.newCallMeter(&req.UserID, entity.PurposeAssist)
	defer meter.flush()
	doc, err := s.store.ownedDocForAI(ctx, req.UserID, req.DocumentID)
	if err != nil {
		return nil, err
	}
	meter.setProject(doc.ProjectID)
	if req.BaseRev != doc.Rev {
		return nil, entity.Conflict("conflict", "文档已更新，请刷新后再试")
	}
	profile, apiKey, release, err := s.resolveProfileSlot(ctx, entity.PurposeAssist)
	if err != nil {
		return nil, err
	}
	defer release()
	meter.setProfile(profile)
	if err = s.checkQuota(ctx, doc.ProjectID, doc.Settings); err != nil {
		return nil, err
	}
	spec := s.projectSpec(doc.ProjectKind)
	entities, err := s.store.loadEntities(ctx, doc.ProjectID)
	if err != nil {
		return nil, err
	}
	mentioned, _ := s.store.mentionedEntityIDs(ctx, doc.ID)
	var mentionedList, otherList []entity.Entity
	for _, e := range entities {
		if mentioned[e.ID] {
			mentionedList = append(mentionedList, e)
		} else {
			otherList = append(otherList, e)
		}
	}
	if len(otherList) > 30 {
		otherList = otherList[:30]
	}
	entityLayer := strings.TrimSpace(entityCards(spec, mentionedList, false))
	if other := strings.TrimSpace(entityCards(spec, otherList, false)); other != "" {
		entityLayer += "\n" + other
	}
	voiceNote := ""
	if req.VoiceEntityID != "" {
		if vid, e := uuid.Parse(req.VoiceEntityID); e == nil {
			for _, en := range entities {
				if en.ID == vid {
					style := attrToString(en.Attributes["speech_style"])
					if style == "" {
						style = "（未填写）"
					}
					voiceNote = "目标口吻角色：" + en.Name + "；说话风格：" + style + "；角色摘要：" + en.Summary
					break
				}
			}
		}
	}
	selection := req.Selection
	if len([]rune(selection)) > 4000 {
		selection = trimRunes(selection, 4000)
	}
	prompt, pv, err := s.renderSystem("assist", map[string]any{
		"KindLabel": kindLabel, "Selection": orNone(selection), "BlockID": orNone(req.BlockID),
		"VoiceNote": voiceNote, "Instruction": orNone(req.Instruction),
	})
	if err != nil {
		return nil, err
	}
	summaries, _ := s.store.priorSummaries(ctx, doc.ProjectID, doc.Path, 2)
	prevTail, _ := s.store.prevDocTail(ctx, doc.ProjectID, doc.Path, 300)
	recent := ""
	if summaries != "" {
		recent = "前序章节摘要：\n" + summaries
	}
	if prevTail != "" {
		recent += "\n\n上一章结尾：\n" + prevTail
	}
	fsRows, _ := s.store.openForeshadowing(ctx, doc.ProjectID)
	maxOut := minInt(profile.Capabilities.MaxOutput, 2048)
	targetText := doc.Text
	if strings.TrimSpace(targetText) == "" {
		targetText = "（文档暂时为空）"
	}
	buildCtx := func(target, entitiesLayer, recentLayer, fsLayer string) (string, error) {
		return AssembleContext(ContextInput{
			ReserveTokens: EstimateTokens(prompt),
			MaxContext:    profile.Capabilities.MaxContext, MaxOutput: maxOut,
			Global:   "项目：" + doc.ProjectName + "（" + doc.ProjectKind + "）；文档：" + doc.Title,
			Entities: entitiesLayer, Foreshadowing: fsLayer, Recent: recentLayer,
			TargetLabel: "文档正文（供参考）", Target: target,
		})
	}
	trimmedTarget := TrimToTokens(targetText, 1600, kind == "continue" || kind == "free")
	ctxText, aerr := buildCtx(trimmedTarget, entityLayer, recent, formatForeshadow(fsRows))
	if aerr != nil {
		ctxText, aerr = buildCtx(TrimToTokens(targetText, 800, true), "", "", "")
		if aerr != nil {
			return nil, aerr
		}
	}
	callCtx, cancel := s.chatContext(ctx)
	defer cancel()
	chatReq := ChatRequest{
		BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
		Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: ctxText}},
		Temperature: 0.7, MaxTokens: maxOut,
	}
	chatRes, text, cerr := runAssistCompletion(callCtx, s.provider, chatReq, profile.Capabilities.Stream, emit)
	if chatRes != nil {
		meter.add(chatRes.Usage)
	}
	if cerr != nil {
		return nil, cerr
	}
	usage := Usage{}
	if chatRes != nil {
		usage = chatRes.Usage
	}
	if text == "" {
		return nil, fmt.Errorf("模型没有返回内容")
	}
	selectionJSON, _ := json.Marshal(map[string]any{"block_id": req.BlockID, "quote": selection})
	var sid uuid.UUID
	if err = s.pool.QueryRow(ctx, `INSERT INTO ai_suggestions
			(project_id, document_id, base_rev, kind, selection, original, generated, status, model_profile_id, prompt_version, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'ready', $8, $9, $10) RETURNING id`,
		doc.ProjectID, doc.ID, req.BaseRev, kind, selectionJSON, selection, text, profile.ID, pv, req.UserID).Scan(&sid); err != nil {
		return nil, err
	}
	return &AssistResult{
		SuggestionID: sid, Generated: text, Model: profile.Model,
		TokensIn: usage.TokensIn, TokensOut: usage.TokensOut,
	}, nil
}

// runAssistCompletion executes one inline completion. Profiles with stream
// enabled forward deltas as they arrive; non-streaming profiles issue a plain
// Chat call and push the finished text through the same SSE emit channel in a
// single chunk. It always returns the text that was produced so a partially
// failed stream can still be metered and reported.
func runAssistCompletion(ctx context.Context, provider Provider, req ChatRequest, stream bool, emit func(string) error) (*ChatResult, string, error) {
	var sb strings.Builder
	if stream {
		req.Stream = true
		res, err := provider.ChatStream(ctx, req, func(delta string) error {
			if delta == "" {
				return nil
			}
			sb.WriteString(delta)
			if emit != nil {
				return emit(delta)
			}
			return nil
		})
		if err != nil {
			return res, strings.TrimSpace(sb.String()), err
		}
		text := strings.TrimSpace(sb.String())
		if text == "" && res != nil {
			text = strings.TrimSpace(res.Content)
		}
		return res, text, nil
	}
	res, err := provider.Chat(ctx, req)
	if err != nil {
		return res, strings.TrimSpace(sb.String()), err
	}
	if res != nil && res.Content != "" {
		sb.WriteString(res.Content)
		if emit != nil {
			if eerr := emit(res.Content); eerr != nil {
				return res, strings.TrimSpace(sb.String()), eerr
			}
		}
	}
	return res, strings.TrimSpace(sb.String()), nil
}

// Ensure time import is used for compile-time defaults.
var _ = time.Now
var _ = errors.Is
